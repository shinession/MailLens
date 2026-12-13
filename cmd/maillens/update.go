package main

// The automatic update (docs/auto_update.md): with update.enabled the process that was started stays as a launcher, the
// service runs as its child, looks for a release now and then, and a new program takes the port over from the running
// one. The code of the launcher, of the service's link to it, of the look for a release and of the files is in
// internal/selfupdate.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"maillens/internal/config"
	"maillens/internal/selfupdate"
	"maillens/internal/version"
	"maillens/internal/web"
)

const (
	// takeOverWait is how long a new service tries to get the port. The launcher usually decides much earlier.
	takeOverWait = 2 * time.Minute
	// retireWait is how long a service that has given up the port goes on with the connections it has accepted: longer
	// than a request may take (the write limit of the web server) and than a kept connection may stay idle.
	retireWait = 3 * time.Minute
	// stopWait is how long a service that is stopped waits for its running requests.
	stopWait = 5 * time.Second
	// backgroundWait is how long a service waits for the notice of unread mail to end: a call to Outlook cannot be
	// interrupted, so one that hangs is not waited for.
	backgroundWait = 15 * time.Second
)

// canUpdate reports why the service cannot replace its program.
func canUpdate(exe string, exeErr error) error {
	if exeErr != nil {
		return fmt.Errorf("the file of this program is not known: %w", exeErr)
	}
	probe, err := os.CreateTemp(filepath.Dir(exe), ".maillens-write-test-*")
	if err != nil {
		return fmt.Errorf("the folder of the program cannot take a new file: %w", err)
	}
	name := probe.Name()
	_ = probe.Close()
	return os.Remove(name)
}

// launch keeps this process as the launcher of the service. args are the arguments of the service: the command and its
// flags.
func launch(ctx context.Context, cfg *config.Config, exe string, args []string, log *slog.Logger) int {
	release := selfupdate.NewRelease(cfg.Update.ReleaseDir, "")
	log.Info("maillens launcher started", "version", version.Version, "release", release.Address(),
		"every", (time.Duration(cfg.Update.IntervalMinutes) * time.Minute).String())
	launcher := &selfupdate.Launcher{Exe: exe, Args: args, Rejected: selfupdate.RejectedFile(exe), Log: log,
		HealthPath: cfg.Web.BasePath + web.HealthPath}
	return launcher.Run(ctx)
}

func newWatcher(cfg *config.Config, exe string, log *slog.Logger) *selfupdate.Watcher {
	return &selfupdate.Watcher{
		Source:   selfupdate.NewRelease(cfg.Update.ReleaseDir, cfg.Update.HMACKey),
		Checker:  selfupdate.ExecChecker{ConfigPath: cfg.Path},
		Rejected: selfupdate.RejectedFile(exe),
		Exe:      exe,
		Version:  version.Version,
		Interval: time.Duration(cfg.Update.IntervalMinutes) * time.Minute,
		Log:      log,
	}
}

// listen opens the port: at once for a service that was started by hand or by its launcher, and, for one that takes
// the port over from a running service, once that one has let it go.
func listen(ctx context.Context, address string, link *selfupdate.Link) (net.Listener, error) {
	if link != nil && link.TakeOver() {
		link.Waiting()
		ln, err := selfupdate.Listen(ctx, "tcp", address, takeOverWait)
		if err != nil {
			return nil, fmt.Errorf("%w (the service that runs did not let the port go)", err)
		}
		return ln, nil
	}
	return web.Listen(address)
}

// service is what "maillens serve" runs besides the web server: the work in the background (the sync and the notice of
// unread mail), the link to a launcher and the look for releases.
type service struct {
	link    *selfupdate.Link           // nil without a launcher
	watcher func() *selfupdate.Watcher // nil when the service does not look for releases
	drain   *selfupdate.Drain          // of the web server, under a launcher

	startWork func(context.Context) // starts the work in the background
	work      context.CancelFunc    // ends it; nil while it has not started
	workDone  []chan struct{}       // closed when a part of it has ended
	log       *slog.Logger
}

// begin starts the work in the background once.
func (s *service) begin(ctx context.Context) {
	if s.work != nil || s.startWork == nil {
		return
	}
	ctx, s.work = context.WithCancel(ctx)
	s.startWork(ctx)
}

// end stops the work in the background and waits for it; the notice of unread mail only for backgroundWait.
func (s *service) end() {
	if s.work == nil {
		return
	}
	s.work()
	limit := time.After(backgroundWait)
	for _, done := range s.workDone {
		select {
		case <-done:
		case <-limit:
			s.log.Warn("the work in the background did not end in time; the service ends without it")
			return
		}
	}
}

// run serves until the service is stopped, the web server fails or a launcher retires it. A service without a launcher
// starts its work at once; one that a launcher started, too, unless it took the port over from a running service: that
// one starts its work, and looks for releases, only when the launcher has accepted it, so that the sync and the notice
// never run in two processes at a time.
func (s *service) run(ctx context.Context, srv *http.Server, ln net.Listener, exe string) error {
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	if s.link == nil {
		s.begin(ctx)
		select {
		case err := <-served:
			s.end()
			return err
		case <-ctx.Done():
			s.end()
			return stopServing(srv)
		}
	}
	if note, ok := selfupdate.TakeMarker(exe); ok && selfupdate.SameVersion(note.To, version.Version) {
		s.log.Info("the program was updated", "from", note.From, "to", note.To)
	}
	var installed chan selfupdate.Installed // set while the service looks for a release
	look := func() {
		if s.watcher == nil || installed != nil {
			return
		}
		found := make(chan selfupdate.Installed, 1)
		installed = found
		go func(w *selfupdate.Watcher) {
			if i := w.Run(ctx); i != nil {
				found <- *i
			}
		}(s.watcher())
	}
	if !s.link.TakeOver() {
		s.begin(ctx)
		look()
	}
	commands := s.link.Commands()
	for {
		select {
		case err := <-served:
			s.end()
			return err
		case <-ctx.Done():
			s.end()
			return stopServing(srv)
		case i := <-installed:
			installed = nil
			s.link.Replace(i)
		case command, open := <-commands:
			switch {
			case !open:
				commands = nil // the service stops: Gone has ended ctx
			case command == selfupdate.CommandConfirmed:
				s.begin(ctx)
				look()
			case command == selfupdate.CommandStay:
				look()
			case command == selfupdate.CommandRetire:
				return s.retire(ctx, srv, ln, served)
			}
		}
	}
}

// retire gives the port up for the new program: the listener closes at once, the work in the background stops, and
// every connection that was accepted is still served, for retireWait at most. A stop of the service shortens that to
// stopWait.
func (s *service) retire(ctx context.Context, srv *http.Server, ln net.Listener, served <-chan error) error {
	s.log.Info("automatic update: not listening any more, the new program takes over; finishing the running requests")
	limit, cancel := context.WithTimeout(context.Background(), retireWait)
	defer cancel()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			select {
			case <-time.After(stopWait):
				cancel()
			case <-done:
			}
		case <-done:
		}
	}()
	drained := make(chan error, 1)
	go func() { drained <- s.drain.Retire(limit, srv, ln, served) }()
	s.end() // while the requests finish: the new program starts its work once it is accepted
	if err := <-drained; err != nil {
		s.log.Warn("automatic update: requests were still running and are cut off", "error", err)
		return nil
	}
	s.log.Info("automatic update: the running requests are finished; the replaced service ends")
	return nil
}

// stopServing stops taking requests and waits for the running ones, for stopWait at most.
func stopServing(srv *http.Server) error {
	wait, cancel := context.WithTimeout(context.Background(), stopWait)
	defer cancel()
	if err := srv.Shutdown(wait); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("requests were still running after %s: %w", stopWait, err)
	}
	return nil
}
