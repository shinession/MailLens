package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/selfupdate"
)

// fakeWork is the work in the background of a service under test: it notes when it starts and when it has ended, a
// moment after it was told to stop, so that a service that does not wait for it is seen.
type fakeWork struct {
	mu      sync.Mutex
	started int
	running bool
}

func (f *fakeWork) attach(s *service) {
	s.startWork = func(ctx context.Context) {
		f.mu.Lock()
		f.started++
		f.running = true
		f.mu.Unlock()
		done := make(chan struct{})
		s.workDone = append(s.workDone, done)
		go func() {
			<-ctx.Done()
			time.Sleep(100 * time.Millisecond) // like a sync that finishes the message it reads
			f.mu.Lock()
			f.running = false
			f.mu.Unlock()
			close(done)
		}()
	}
}

func (f *fakeWork) state() (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.started, f.running
}

// launcherSide is what a launcher has of a service under test: the input it writes commands to and the events it reads.
type launcherSide struct {
	commands *io.PipeWriter
	events   *bufio.Scanner
}

func (l launcherSide) tell(t *testing.T, command string) {
	t.Helper()
	if _, err := io.WriteString(l.commands, command+"\n"); err != nil {
		t.Fatal(err)
	}
}

// launched is a service with a link to a launcher of the test, a page that answers "page" (slowly when the path is
// /slow) and the fake work.
func launched(t *testing.T, takeOver bool) (*service, launcherSide, *fakeWork, *http.Server) {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	t.Cleanup(func() { _ = inW.Close(); _ = outR.Close() })
	link := selfupdate.NewLink(inR, outW, takeOver)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(300 * time.Millisecond)
		}
		_, _ = io.WriteString(w, "page")
	}), IdleTimeout: 300 * time.Millisecond} // a kept connection lets a retired service end when it has been idle this long
	svc := &service{link: link, log: slog.New(slog.DiscardHandler)}
	svc.drain = selfupdate.Follow(srv)
	work := &fakeWork{}
	work.attach(svc)
	return svc, launcherSide{commands: inW, events: bufio.NewScanner(outR)}, work, srv
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestAServiceWithoutALauncherWorksAtOnceAndStopsItsWork(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	svc := &service{log: slog.New(slog.DiscardHandler)}
	work := &fakeWork{}
	work.attach(svc)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- svc.run(ctx, &http.Server{Handler: http.NotFoundHandler()}, ln, "") }()
	waitUntil(t, "the start of the work", func() bool { n, running := work.state(); return n == 1 && running })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("a stop: %v", err)
	}
	if _, running := work.state(); running {
		t.Error("the work runs on after the service stopped")
	}
}

func TestAServiceThatALauncherStartedWorksAtOnce(t *testing.T) {
	svc, _, work, srv := launched(t, false)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = svc.run(ctx, srv, ln, "") }()
	waitUntil(t, "the start of the work", func() bool { n, _ := work.state(); return n == 1 })
}

// A new program that takes the port over starts its work only when the launcher has accepted it: until then the
// service that it replaces may still be in the middle of a sync, and a new program that is taken back never did any.
func TestANewProgramStartsItsWorkOnlyWhenItIsAccepted(t *testing.T) {
	svc, launcher, work, srv := launched(t, true)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = svc.run(ctx, srv, ln, "") }()
	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	launcher.tell(t, selfupdate.CommandStay) // not an acceptance
	time.Sleep(100 * time.Millisecond)
	if n, _ := work.state(); n != 0 {
		t.Fatal("the work started before the launcher accepted the new program")
	}
	launcher.tell(t, selfupdate.CommandConfirmed)
	waitUntil(t, "the start of the work", func() bool { n, running := work.state(); return n == 1 && running })
	launcher.tell(t, selfupdate.CommandConfirmed) // a second word does not start it twice
	time.Sleep(100 * time.Millisecond)
	if n, _ := work.state(); n != 1 {
		t.Errorf("the work started %d times", n)
	}
}

// A service that is retired lets the port go at once, stops its work, still answers the request it was serving, and
// ends.
func TestARetiredServiceLetsThePortGoAndFinishesItsRequests(t *testing.T) {
	svc, launcher, work, srv := launched(t, false)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan error, 1)
	go func() { ended <- svc.run(ctx, srv, ln, "") }()
	waitUntil(t, "the start of the work", func() bool { n, _ := work.state(); return n == 1 })

	answer := make(chan string, 1)
	go func() {
		resp, err := http.Get("http://" + address + "/slow")
		if err != nil {
			answer <- "error: " + err.Error()
			return
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		answer <- string(b)
	}()
	time.Sleep(100 * time.Millisecond) // the slow request is running
	launcher.tell(t, selfupdate.CommandRetire)
	var next net.Listener
	waitUntil(t, "the port to be free", func() bool {
		next, err = net.Listen("tcp", address)
		return err == nil
	})
	defer next.Close()
	select {
	case <-ended:
		t.Fatal("the retired service ended before its running request was answered")
	default:
	}
	if got := <-answer; got != "page" {
		t.Errorf("the running request got %q", got)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("a retired service ends without an error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the retired service did not end")
	}
	if _, running := work.state(); running {
		t.Error("the work runs on after the service was retired")
	}
}

// When the launcher goes away the commands end; the service is stopped through its context (cmdServe ties it to
// Gone).
func TestTheLinkSaysWhenTheLauncherIsGone(t *testing.T) {
	inR, inW := io.Pipe()
	link := selfupdate.NewLink(inR, io.Discard, false)
	_ = inW.Close()
	select {
	case <-link.Gone():
	case <-time.After(5 * time.Second):
		t.Fatal("Gone did not close")
	}
}

// The events of a service reach the launcher as JSON lines; what else it prints passes through.
func TestTheServiceSaysWhereItListens(t *testing.T) {
	svc, launcher, _, _ := launched(t, true)
	go svc.link.Waiting()
	if !launcher.events.Scan() || !strings.Contains(launcher.events.Text(), `"event":"waiting"`) {
		t.Fatalf("event %q", launcher.events.Text())
	}
	go svc.link.Listening("127.0.0.1:8766")
	if !launcher.events.Scan() || launcher.events.Text() != `{"event":"listening","address":"127.0.0.1:8766"}` {
		t.Fatalf("event %q", launcher.events.Text())
	}
}

func TestAProgramInAFolderThatTakesNoNewFileCannotUpdate(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	if err := canUpdate(exe, nil); err != nil {
		t.Errorf("a folder that takes a file: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("the test file was left: %v", entries)
	}
	if err := canUpdate(filepath.Join(dir, "missing", "maillens.exe"), nil); err == nil {
		t.Error("a folder that is not there")
	}
	if err := canUpdate("", errors.New("no path")); err == nil || !strings.Contains(err.Error(), "not known") {
		t.Errorf("a program without a known file: %v", err)
	}
}
