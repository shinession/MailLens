package selfupdate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Launcher keeps the service running as a child process and moves it to a new program without a time in which the port
// is closed. It does not replace itself: it stays the program it was started as until it is stopped.
type Launcher struct {
	Exe      string   // the file the launcher was started from; a new program takes its place there
	Args     []string // its flags; the service gets the same
	Rejected Rejected
	Log      *slog.Logger
	// HealthPath is the address of the health route of the service, which answers {"status":"ok","version":...}.
	HealthPath string

	// How long the launcher waits; zero means the value in the comment.
	StartWait  time.Duration // for a new program to be ready for the port (1 minute)
	ListenWait time.Duration // for it to listen, once the service it replaces has been told to stop listening (10 s)
	HealthWait time.Duration // for its health route to answer as its version (30 s)
	Probation  time.Duration // for it to go on running before it is accepted (1 minute)
	StopWait   time.Duration // for the services to end when the launcher stops, before they are ended (2 minutes)
	Pause      time.Duration // before a service that ended unexpectedly is started again (1 s, doubled up to 1 minute)

	start  func(takeOver bool) (process, error)                     // Exe as a child process when nil
	health func(ctx context.Context, address, version string) error // askHealth of HealthPath when nil
}

const (
	// steady is how long a service has to have listened for the pause before a new start to begin again at Pause.
	steady = 10 * time.Minute
	// signalGrace is how long the launcher waits to learn that it is being stopped itself, when a new program ends
	// with the code 0: Ctrl+C reaches both, in no fixed order.
	signalGrace = time.Second
	// killWait is how long the launcher waits for a process it has ended.
	killWait = 10 * time.Second
)

var (
	errStopping = errors.New("the launcher is being stopped")
	errTooLong  = errors.New("it did not happen in time")
)

// process is a service the launcher has started.
type process interface {
	events() <-chan event // the last one is eventExit; then the channel is closed
	send(command string) error
	stop() // ends the commands: the service stops, as when the launcher is gone
	kill()
}

// service is what the launcher knows about a service process.
type service struct {
	process   process
	waiting   bool      // it has said that it wants the port
	address   string    // where it listens
	listening time.Time // since when; zero before
	ended     bool
	code      int
}

type message struct {
	from *service
	event
}

// launch is a launcher that runs.
type launch struct {
	Launcher
	ctx      context.Context
	messages chan message
	live     map[*service]struct{}
}

// Run runs the service until ctx ends or the service ends on request, and returns the exit code for the launcher. A
// service that fails after it has served is started again; one that never came up ends the launcher with its code.
func (l *Launcher) Run(ctx context.Context) int {
	r := &launch{Launcher: l.withDefaults(), ctx: ctx, messages: make(chan message, 64), live: map[*service]struct{}{}}
	current, err := r.begin(false)
	if err != nil {
		r.Log.Error("the service cannot be started", "error", err)
		return 1
	}
	served := false // a service of this launcher has listened
	pause := r.Pause
	for {
		if current != nil && !current.listening.IsZero() {
			served = true
		}
		if current != nil && current.ended {
			if ctx.Err() != nil || current.code == 0 || !served {
				return r.finish(current.code) // stopped on request, or never up: a wrong setting, a port that is taken
			}
			if !current.listening.IsZero() && time.Since(current.listening) >= steady {
				pause = r.Pause
			}
			r.Log.Error("the service ended unexpectedly; it is started again", "code", current.code, "in", pause.String())
			current = nil
		}
		if current == nil {
			if !r.rest(pause) {
				return r.finish(0)
			}
			pause = min(2*pause, time.Minute)
			if current, err = r.begin(false); err != nil {
				r.Log.Error("the service cannot be started", "error", err)
			}
			continue
		}
		select {
		case <-ctx.Done():
			return r.finish(0)
		case m := <-r.messages:
			r.note(m)
			if m.from == current && m.Event == eventReplace {
				current = r.replace(current, m.event)
			}
		}
	}
}

// replace starts the program that the service old has put in place, gives it the port and watches it. It returns the
// service that serves from now on: the new one; old, when the new one was refused before old stopped listening; or one
// of the previous program after the new one was taken back. It returns nil when nothing could be started.
func (r *launch) replace(old *service, rep event) *service {
	r.Log.Info("automatic update: starting the new program", "version", rep.Version)
	next, err := r.begin(true)
	if err == nil {
		err = r.until(next, r.StartWait, func() bool { return next.waiting })
	}
	switch {
	case errors.Is(err, errStopping):
		return old
	case err != nil:
		r.takeBack(next, rep, fmt.Errorf("it did not get ready for the port: %w", err))
		r.tell(old, CommandStay)
		return old
	}
	r.tell(old, CommandRetire)
	listens := func() bool { return !next.listening.IsZero() }
	err = r.until(next, r.ListenWait, listens)
	if errors.Is(err, errTooLong) && !old.ended {
		r.Log.Warn("automatic update: the new program cannot listen yet; the service it replaces is ended")
		r.end(old)
		err = r.until(next, r.ListenWait, listens)
	}
	if err == nil {
		r.Log.Info("automatic update: the new program has taken the port over", "version", rep.Version, "listen", next.address)
		err = r.watch(next, rep.Version)
	}
	switch {
	case errors.Is(err, errStopping):
		return next
	case err != nil:
		return r.goBack(next, rep, err)
	}
	r.tell(next, CommandConfirmed)
	r.Log.Info("automatic update: the new program is accepted", "version", rep.Version)
	return next
}

// watch looks after a program that has taken the port over: its health route has to answer as its version, and it has
// to go on running until the probation is over.
func (r *launch) watch(s *service, version string) error {
	ctx, cancel := context.WithCancel(r.ctx)
	defer cancel()
	answer := make(chan error, 1)
	go func(address string) { answer <- r.ask(ctx, address, version) }(s.address)
	probation := time.NewTimer(r.Probation)
	defer probation.Stop()
	healthy, over := false, false
	for !healthy || !over {
		if s.ended {
			return r.endedEarly(s)
		}
		select {
		case m := <-r.messages:
			r.note(m)
		case err := <-answer:
			if err != nil {
				return err
			}
			healthy = true
		case <-probation.C:
			over = true
		case <-r.ctx.Done():
			return errStopping
		}
	}
	return nil
}

// ask asks the health route until it answers as version, for HealthWait at most.
func (r *launch) ask(ctx context.Context, address, version string) error {
	pause := min(time.Second, r.HealthWait/10+time.Millisecond)
	deadline := time.Now().Add(r.HealthWait)
	for {
		err := r.health(ctx, address, version)
		if err == nil || ctx.Err() != nil {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("its health route did not answer as version %s within %s: %w", version, r.HealthWait, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(pause):
		}
	}
}

// takeBack ends a new program, puts the previous one back in its place and records the release, so that it is not
// installed again.
func (r *launch) takeBack(next *service, rep event, why error) {
	r.Log.Error("automatic update: the new program is taken back", "version", rep.Version, "reason", why)
	if next != nil {
		r.end(next)
	}
	if err := r.Rejected.Add(Rejection{SHA256: rep.SHA256, Version: rep.Version, Reason: why.Error(), At: time.Now()}); err != nil {
		r.Log.Error("automatic update: the release cannot be recorded, so it may be installed again", "error", err)
	}
	if err := restore(r.Exe, rep.Previous, rep.Version); err != nil {
		r.Log.Error("automatic update: the previous program cannot be put back", "previous_program", rep.Previous, "error", err)
	}
}

// goBack takes back a program that was given the port and did not work, and starts the previous one.
func (r *launch) goBack(next *service, rep event, why error) *service {
	r.takeBack(next, rep, why)
	previous, err := r.begin(true)
	if err != nil {
		r.Log.Error("the previous program cannot be started", "error", err)
		return nil
	}
	r.tell(previous, CommandConfirmed) // it may look for releases: the one that was taken back is recorded
	err = r.until(previous, r.StartWait+r.ListenWait, func() bool { return !previous.listening.IsZero() })
	switch {
	case err == nil:
		r.Log.Info("automatic update: the previous program serves again")
	case !errors.Is(err, errStopping):
		r.Log.Error("the previous program does not serve yet", "error", err)
	}
	return previous
}

func (r *launch) begin(takeOver bool) (*service, error) {
	p, err := r.start(takeOver)
	if err != nil {
		return nil, err
	}
	s := &service{process: p}
	r.live[s] = struct{}{}
	go func() {
		for e := range p.events() {
			r.messages <- message{s, e}
		}
	}()
	return s, nil
}

// note keeps what a service said.
func (r *launch) note(m message) {
	switch s := m.from; m.Event {
	case eventWaiting:
		s.waiting = true
	case eventListening:
		s.address, s.listening = m.Address, time.Now()
	case eventExit:
		s.ended, s.code = true, m.code
		delete(r.live, s)
		r.Log.Info("a service process ended", "code", m.code)
	}
}

// until takes what the services say until done is true. It gives up when the service s ends, when limit has passed or
// when the launcher is stopped.
func (r *launch) until(s *service, limit time.Duration, done func() bool) error {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for !done() {
		if s.ended {
			return r.endedEarly(s)
		}
		select {
		case m := <-r.messages:
			r.note(m)
		case <-timer.C:
			return fmt.Errorf("%w (%s)", errTooLong, limit)
		case <-r.ctx.Done():
			return errStopping
		}
	}
	return nil
}

// endedEarly says what it means that a new program has ended.
func (r *launch) endedEarly(s *service) error {
	if s.code == 0 {
		select {
		case <-r.ctx.Done():
		case <-time.After(signalGrace):
		}
	}
	if r.ctx.Err() != nil {
		return errStopping
	}
	if s.listening.IsZero() {
		return fmt.Errorf("it ended with code %d", s.code)
	}
	return fmt.Errorf("it ended with code %d %s after it had taken the port over", s.code, time.Since(s.listening).Round(time.Second))
}

// rest waits for d; false when the launcher is stopped meanwhile.
func (r *launch) rest(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return false
		case m := <-r.messages:
			r.note(m)
		case <-timer.C:
			return true
		}
	}
}

func (r *launch) tell(s *service, command string) {
	if s.ended {
		return
	}
	if err := s.process.send(command); err != nil {
		r.Log.Warn("a service process cannot be told what to do", "command", command, "error", err)
	}
}

// end ends a service at once and waits for it.
func (r *launch) end(s *service) {
	if s.ended {
		return
	}
	s.process.kill()
	timer := time.NewTimer(killWait)
	defer timer.Stop()
	for !s.ended {
		select {
		case m := <-r.messages:
			r.note(m)
		case <-timer.C:
			r.Log.Warn("a service process did not end")
			return
		}
	}
}

// finish stops all services and returns code. What stops the launcher from the console stops them as well; ending
// their commands does so in any case.
func (r *launch) finish(code int) int {
	for s := range r.live {
		s.process.stop()
	}
	timer := time.NewTimer(r.StopWait)
	defer timer.Stop()
	killed := false
	for len(r.live) > 0 {
		select {
		case m := <-r.messages:
			r.note(m)
		case <-timer.C:
			if killed {
				return code
			}
			r.Log.Warn("services did not stop in time; they are ended", "services", len(r.live))
			for s := range r.live {
				s.process.kill()
			}
			killed = true
			timer.Reset(killWait)
		}
	}
	return code
}

func (l *Launcher) withDefaults() Launcher {
	d := *l
	for _, w := range []struct {
		value    *time.Duration
		standard time.Duration
	}{{&d.StartWait, time.Minute}, {&d.ListenWait, 10 * time.Second}, {&d.HealthWait, 30 * time.Second},
		{&d.Probation, time.Minute}, {&d.StopWait, 2 * time.Minute}, {&d.Pause, time.Second}} {
		if *w.value <= 0 {
			*w.value = w.standard
		}
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	if d.start == nil {
		d.start = l.execute
	}
	if d.health == nil {
		path := l.HealthPath
		d.health = func(ctx context.Context, address, version string) error {
			return askHealth(ctx, address, path, version)
		}
	}
	return d
}

// restore puts the previous program back where the new one is. The new one is kept as <name>.rejected-<version>.exe,
// the last one that was taken back only.
func restore(exe, previous, version string) error {
	if previous == "" {
		return errors.New("it is not known where it was kept")
	}
	if _, err := os.Stat(previous); err != nil {
		return err
	}
	ext := filepath.Ext(exe)
	prefix := strings.TrimSuffix(exe, ext) + ".rejected-"
	if entries, err := os.ReadDir(filepath.Dir(exe)); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), filepath.Base(prefix)) && strings.HasSuffix(e.Name(), ext) {
				_ = os.Remove(filepath.Join(filepath.Dir(exe), e.Name()))
			}
		}
	}
	rejected := prefix + version + ext
	if err := rename(exe, rejected); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := rename(previous, exe); err != nil {
		_ = rename(rejected, exe)
		return err
	}
	return nil
}

// healthClient asks a service on this computer, without a proxy of the environment.
var healthClient = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 5 * time.Second}

// askHealth asks the health route (path) of the service that listens on address whether it is the one of version.
func askHealth(ctx context.Context, address, path, version string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+path, nil)
	if err != nil {
		return err
	}
	resp, err := healthClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("it answered %s", resp.Status)
	}
	var answer struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&answer); err != nil {
		return fmt.Errorf("its answer cannot be read: %w", err)
	}
	if answer.Status != "ok" || !SameVersion(answer.Version, version) {
		return fmt.Errorf("it answered status %q, version %q", answer.Status, answer.Version)
	}
	return nil
}

// child is a service as a child process.
type child struct {
	cmd *exec.Cmd
	out chan event

	mu sync.Mutex
	in io.WriteCloser
}

// execute starts the program at Exe as a service: with the console of the launcher for its log, and with pipes for
// the commands and the events.
func (l *Launcher) execute(takeOver bool) (process, error) {
	cmd := exec.Command(l.Exe, l.Args...)
	cmd.Env = serviceEnvironment(os.Environ(), takeOver)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := &child{cmd: cmd, in: in, out: make(chan event, 4)}
	go c.read(out)
	return c, nil
}

func serviceEnvironment(env []string, takeOver bool) []string {
	out := withoutLauncher(env)
	out = append(out, EnvLauncher+"="+strconv.Itoa(os.Getpid()))
	if takeOver {
		out = append(out, EnvTakeOver+"=1")
	}
	return out
}

// withoutLauncher is env without the variables that a launcher sets for its service.
func withoutLauncher(env []string) []string {
	var out []string
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(name, EnvLauncher) && !strings.EqualFold(name, EnvTakeOver) {
			out = append(out, entry)
		}
	}
	return out
}

func (c *child) read(out io.Reader) {
	defer close(c.out)
	lines := bufio.NewScanner(out)
	for lines.Scan() {
		var e event
		if json.Unmarshal(lines.Bytes(), &e) == nil && e.Event != "" && e.Event != eventExit {
			c.out <- e
			continue
		}
		_, _ = fmt.Fprintln(os.Stdout, lines.Text())
	}
	_, _ = io.Copy(io.Discard, out) // a line too long for the scanner must not block the service
	_ = c.cmd.Wait()
	code := 1
	if c.cmd.ProcessState != nil {
		code = c.cmd.ProcessState.ExitCode()
	}
	c.out <- event{Event: eventExit, code: code}
}

func (c *child) events() <-chan event { return c.out }

func (c *child) send(command string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := fmt.Fprintln(c.in, command)
	return err
}

func (c *child) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.in.Close()
}

func (c *child) kill() { _ = c.cmd.Process.Kill() }
