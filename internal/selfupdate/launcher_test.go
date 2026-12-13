package selfupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake is a service process that does what its script says.
type fake struct {
	takeOver bool
	out      chan event
	sent     chan string   // the commands it got
	done     chan struct{} // closed when it has ended
	retired  chan struct{} // closed at the command retire
	react    func(*fake, string)

	mu    sync.Mutex
	ended bool
}

func (f *fake) events() <-chan event { return f.out }

func (f *fake) send(command string) error {
	f.sent <- command
	if command == CommandRetire {
		close(f.retired)
	}
	if f.react != nil {
		f.react(f, command)
	}
	return nil
}

func (f *fake) stop() { f.exit(0) }
func (f *fake) kill() { f.exit(1) }

func (f *fake) say(e event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ended {
		f.out <- e
	}
}

func (f *fake) listen() { f.say(event{Event: eventListening, Address: "127.0.0.1:1"}) }

func (f *fake) exit(code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.ended {
		f.ended = true
		f.out <- event{Event: eventExit, code: code}
		close(f.out)
		close(f.done)
	}
}

// bench runs a launcher whose processes are fakes. The files are as after a watcher has put a new program in place.
type bench struct {
	t             *testing.T
	exe, previous string
	rejected      Rejected
	launcher      *Launcher
	started       chan *fake
	cancel        context.CancelFunc
	result        chan int

	mu      sync.Mutex
	health  func(version string) error
	scripts []func(*fake)
}

func newBench(t *testing.T, scripts ...func(*fake)) *bench {
	t.Helper()
	dir := t.TempDir()
	b := &bench{t: t, exe: filepath.Join(dir, "maillens.exe"), previous: filepath.Join(dir, "maillens.old-0.2.1.exe"),
		started: make(chan *fake, 8), result: make(chan int, 1), scripts: scripts,
		health: func(string) error { return nil }}
	put(t, b.exe, "new")
	put(t, b.previous, "old")
	b.rejected = RejectedFile(b.exe)
	b.launcher = &Launcher{Exe: b.exe, Rejected: b.rejected,
		StartWait: 2 * time.Second, ListenWait: 300 * time.Millisecond, HealthWait: 200 * time.Millisecond,
		Probation: 100 * time.Millisecond, StopWait: time.Second, Pause: 10 * time.Millisecond,
		start: func(takeOver bool) (process, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if len(b.scripts) == 0 {
				return nil, errors.New("no start was expected")
			}
			f := &fake{takeOver: takeOver, out: make(chan event, 16), sent: make(chan string, 16), done: make(chan struct{}), retired: make(chan struct{})}
			script := b.scripts[0]
			b.scripts = b.scripts[1:]
			script(f)
			b.started <- f
			return f, nil
		},
		health: func(_ context.Context, _, version string) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.health(version)
		}}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	t.Cleanup(cancel)
	go func() { b.result <- b.launcher.Run(ctx) }()
	return b
}

func (b *bench) process() *fake {
	b.t.Helper()
	select {
	case f := <-b.started:
		return f
	case <-time.After(5 * time.Second):
		b.t.Fatal("no process was started")
		return nil
	}
}

func (b *bench) command(f *fake, want string) {
	b.t.Helper()
	select {
	case got := <-f.sent:
		if got != want {
			b.t.Fatalf("command %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		b.t.Fatalf("the command %q did not come", want)
	}
}

func (b *bench) code() int {
	b.t.Helper()
	select {
	case code := <-b.result:
		return code
	case <-time.After(5 * time.Second):
		b.t.Fatal("the launcher did not end")
		return -1
	}
}

func (b *bench) replace(f *fake) {
	f.say(event{Event: eventReplace, Version: "0.2.2", SHA256: "abcd", Previous: b.previous})
}

// takenBack asserts that the previous program is back in place and the release is recorded.
func (b *bench) takenBack(reason string) {
	b.t.Helper()
	if got := content(b.t, b.exe); got != "old" {
		b.t.Errorf("program = %q, want the previous one", got)
	}
	if got := content(b.t, strings.TrimSuffix(b.exe, ".exe")+".rejected-0.2.2.exe"); got != "new" {
		b.t.Errorf("the program that was taken back = %q", got)
	}
	if got, no := b.rejected.Reason("abcd"); !no || !strings.Contains(got, reason) {
		b.t.Errorf("recorded reason %q (%v), want %q", got, no, reason)
	}
}

func (b *bench) kept() {
	b.t.Helper()
	if got := content(b.t, b.exe); got != "new" {
		b.t.Errorf("program = %q, want the new one", got)
	}
	if reason, no := b.rejected.Reason("abcd"); no {
		b.t.Errorf("recorded as taken back: %s", reason)
	}
}

func serving(f *fake) { f.listen() }

// successor waits for the port and listens once old has been told to give it up.
func successor(old **fake) func(*fake) {
	return func(f *fake) {
		f.say(event{Event: eventWaiting})
		before := *old
		go func() {
			<-before.retired
			f.listen()
		}()
	}
}

func TestTheLauncherMovesToANewProgram(t *testing.T) {
	var a *fake
	b := newBench(t, serving, successor(&a))
	a = b.process()
	if a.takeOver {
		t.Fatal("the first service takes no port over")
	}
	b.replace(a)
	next := b.process()
	if !next.takeOver {
		t.Fatal("the new program takes the port over")
	}
	b.command(a, CommandRetire)
	began := time.Now()
	b.command(next, CommandConfirmed)
	if time.Since(began) < 50*time.Millisecond {
		t.Error("accepted before the probation was over")
	}
	a.exit(0) // the replaced service has finished its requests; the launcher goes on
	select {
	case code := <-b.result:
		t.Fatalf("the launcher ended with %d", code)
	case <-time.After(100 * time.Millisecond):
	}
	b.cancel()
	if code := b.code(); code != 0 {
		t.Fatalf("code %d", code)
	}
	<-next.done
	b.kept()
}

func TestAProgramThatDoesNotGetReadyLeavesTheRunningServiceAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		script func(*fake)
		reason string
	}{
		"it fails":          {func(f *fake) { f.exit(2) }, "ended with code 2"},
		"it hangs":          {func(*fake) {}, "did not happen in time"},
		"it ends by itself": {func(f *fake) { f.exit(0) }, "ended with code 0"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, serving, tc.script)
			a := b.process()
			b.replace(a)
			next := b.process()
			b.command(a, CommandStay)
			<-next.done
			b.takenBack(tc.reason)
			b.cancel()
			if code := b.code(); code != 0 {
				t.Fatalf("code %d", code)
			}
		})
	}
}

func TestAServiceThatKeepsThePortIsEnded(t *testing.T) {
	var a *fake
	b := newBench(t, serving, func(f *fake) {
		f.say(event{Event: eventWaiting})
		before := a
		go func() {
			<-before.done // the port is free only when the service is gone
			f.listen()
		}()
	})
	a = b.process()
	b.replace(a)
	next := b.process()
	b.command(a, CommandRetire)
	b.command(next, CommandConfirmed)
	<-a.done
	b.cancel()
	b.code()
	b.kept()
}

func TestAProgramThatDoesNotWorkWithThePortIsTakenBack(t *testing.T) {
	for name, tc := range map[string]struct {
		after   func(*fake) // what the new program does once it listens
		healthy bool
		reason  string
	}{
		"its health route fails":        {func(*fake) {}, false, "health route did not answer as version 0.2.2"},
		"it fails during the probation": {func(f *fake) { time.Sleep(20 * time.Millisecond); f.exit(3) }, true, "ended with code 3"},
	} {
		t.Run(name, func(t *testing.T) {
			var a *fake
			b := newBench(t, serving, func(f *fake) {
				f.say(event{Event: eventWaiting})
				before := a
				go func() {
					<-before.retired
					f.listen()
					tc.after(f)
				}()
			}, func(f *fake) { // the previous program again
				f.say(event{Event: eventWaiting})
				f.listen()
			})
			b.mu.Lock()
			b.health = func(version string) error {
				if tc.healthy {
					return nil
				}
				return fmt.Errorf("no answer from %s", version)
			}
			b.mu.Unlock()
			a = b.process()
			b.replace(a)
			next := b.process()
			b.command(a, CommandRetire)
			again := b.process()
			if !again.takeOver {
				t.Error("the previous program waits for the port if it has to")
			}
			b.command(again, CommandConfirmed)
			<-next.done
			b.takenBack(tc.reason)
			b.cancel()
			if code := b.code(); code != 0 {
				t.Fatalf("code %d", code)
			}
		})
	}
}

func TestAStopDuringAnUpdateTakesNothingBack(t *testing.T) {
	for name, script := range map[string]func(*fake){
		"while the new program starts": func(*fake) {},
		"during the probation": func(f *fake) {
			f.say(event{Event: eventWaiting})
			f.listen()
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, serving, script)
			a := b.process()
			b.replace(a)
			next := b.process()
			time.Sleep(30 * time.Millisecond)
			b.cancel()
			if code := b.code(); code != 0 {
				t.Fatalf("code %d", code)
			}
			<-a.done
			<-next.done
			b.kept()
		})
	}
}

func TestAStopThatReachesTheNewProgramFirstTakesNothingBack(t *testing.T) {
	b := newBench(t, serving, func(f *fake) { f.exit(0) })
	a := b.process()
	b.replace(a)
	b.process()
	time.Sleep(50 * time.Millisecond) // Ctrl+C has ended the new program; it reaches the launcher a moment later
	b.cancel()
	b.code()
	b.kept()
}

func TestAServiceThatFailsIsStartedAgain(t *testing.T) {
	b := newBench(t, serving, serving, serving)
	for range 2 {
		f := b.process()
		if f.takeOver {
			t.Error("a new start takes no port over")
		}
		time.Sleep(20 * time.Millisecond)
		f.exit(1)
	}
	last := b.process()
	b.cancel()
	if code := b.code(); code != 0 {
		t.Fatalf("code %d", code)
	}
	<-last.done
}

func TestAServiceThatNeverComesUpEndsTheLauncher(t *testing.T) {
	b := newBench(t, func(f *fake) { f.exit(2) })
	if code := b.code(); code != 2 {
		t.Fatalf("code %d, want the one of the service", code)
	}
}

func TestAServiceThatEndsOnRequestEndsTheLauncher(t *testing.T) {
	b := newBench(t, serving)
	f := b.process()
	f.exit(0)
	if code := b.code(); code != 0 {
		t.Fatalf("code %d", code)
	}
}

func TestOnlyTheLastProgramThatWasTakenBackIsKept(t *testing.T) {
	dir := t.TempDir()
	exe, previous := filepath.Join(dir, "maillens.exe"), filepath.Join(dir, "maillens.old-1.exe")
	put(t, exe, "new")
	put(t, filepath.Join(dir, "maillens.rejected-0.9.exe"), "older")
	if err := restore(exe, previous, "2"); err == nil || content(t, exe) != "new" {
		t.Fatalf("without the previous program nothing moves: %v", err)
	}
	put(t, previous, "old")
	if err := restore(exe, previous, "2"); err != nil || content(t, exe) != "old" || content(t, filepath.Join(dir, "maillens.rejected-2.exe")) != "new" {
		t.Fatalf("restore: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "maillens.rejected-0.9.exe")); !os.IsNotExist(err) {
		t.Errorf("an older one stays: %v", err)
	}
}

func TestTheHealthRouteHasToNameTheVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/maillens/api/health" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, `{"status":"ok","version":"0.2.2"}`)
	}))
	defer srv.Close()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range []string{"127.0.0.1:" + port, "0.0.0.0:" + port, "[::]:" + port} {
		if err := askHealth(context.Background(), address, "/maillens/api/health", "v0.2.2"); err != nil {
			t.Errorf("%s: %v", address, err)
		}
	}
	if err := askHealth(context.Background(), "127.0.0.1:"+port, "/maillens/api/health", "0.2.3"); err == nil || !strings.Contains(err.Error(), `version "0.2.2"`) {
		t.Errorf("another version: %v", err)
	}
	if err := askHealth(context.Background(), "127.0.0.1:"+port, "/api/health", "0.2.2"); err == nil {
		t.Error("another path must not do")
	}
	// the launcher asks the path it was given
	l := (&Launcher{HealthPath: "/maillens/api/health"}).withDefaults()
	if err := l.health(context.Background(), "127.0.0.1:"+port, "0.2.2"); err != nil {
		t.Errorf("the health route of the launcher: %v", err)
	}
}
