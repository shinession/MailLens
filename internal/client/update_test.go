package client

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/ingest"
	"maillens/internal/model"
	"maillens/internal/source/fake"
)

// logBuffer is a log that a test reads while the client writes it.
type logBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) count(s string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Count(l.b.String(), s)
}

// updatingApp is a client of Jane that is signed in and follows the page of e, with a program file of its own and an hour
// that passes in a moment (a minute is 10 ms). It is not started yet.
func (e *pageEnv) updatingApp(t *testing.T) (app *App, exe string, win *fakeWindow, log *logBuffer) {
	t.Helper()
	exe = filepath.Join(t.TempDir(), "maillens.exe")
	if err := os.WriteFile(exe, []byte("the old program"), 0o700); err != nil {
		t.Fatal(err)
	}
	app, _ = e.app(t, fake.New(mailbox(mailItem("e1", "Lunch", 1, "jane@example.com"))), &fakePlatform{})
	log, win = &logBuffer{}, &fakeWindow{}
	app.log = slog.New(slog.NewTextHandler(log, nil))
	app.upd = newUpdater(exe, "0.3.2", app.log)
	app.upd.verify = func(_ context.Context, path string) (string, error) { // the program says the version that it holds
		b, err := os.ReadFile(path)
		return "maillens " + string(b), err
	}
	app.minute, app.firstLook = 10*time.Millisecond, 10*time.Millisecond
	app.SetUI(win)
	if err := app.SignIn("jane01", "pw"); err != nil {
		t.Fatal(err)
	}
	return app, exe, win, log
}

// page has the page run another version from now on.
func (e *pageEnv) page(t *testing.T, app *App, version string) {
	t.Helper()
	if err := os.WriteFile(e.program, []byte(version), 0o600); err != nil {
		t.Fatal(err)
	}
	e.cfg.Version = version
	e.start()
	app.mu.Lock()
	app.remote.base = e.srv.URL + "/maillens"
	app.mu.Unlock()
}

func start(t *testing.T, app *App, updateMinutes *int) {
	t.Helper()
	if err := app.StartSync(Choices{MailboxName: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone, UpdateMinutes: updateMinutes}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, "the first run", func(s State) bool { return s.Status != nil && s.Status.State == StateIdle })
}

func program(t *testing.T, exe string) string {
	t.Helper()
	b, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func minutes(n int) *int { return &n }

func TestTheClientLooksAgainAndAgainAndUpdatesByItself(t *testing.T) {
	e := newPageEnv(t)
	app, exe, win, log := e.updatingApp(t)
	e.page(t, app, "0.3.2")
	app.Start()
	start(t, app, nil)

	// nothing newer: the window says when it looked, and what the page runs; the log is not filled with it
	s := waitFor(t, app, "the first look", func(s State) bool { return !s.Update.Checked.IsZero() })
	if s.Update.Page != "0.3.2" || s.Update.Available != "" || !s.Update.Auto || *s.Settings.UpdateMinutes != DefaultUpdateMinutes {
		t.Errorf("nothing newer: %+v", s.Update)
	}
	first := s.Update.Checked
	s = waitFor(t, app, "another look", func(s State) bool { return s.Update.Checked.After(first) })
	if d := s.Update.Checked.Sub(first); d < DefaultUpdateMinutes*app.minute || d > 8*DefaultUpdateMinutes*app.minute {
		t.Errorf("it looks again after %s", d)
	}
	if n := log.count("new version"); n != 0 {
		t.Errorf("%d lines about looks that found nothing", n)
	}

	// the page cannot be asked: the window says so, the log once
	e.srv.Close()
	s = waitFor(t, app, "a page that is away", func(s State) bool { return s.Update.CheckError != "" })
	if s.Update.CheckCode != "unreachable" || s.Update.Page != "" {
		t.Errorf("a page that is away: %+v", s.Update)
	}
	first = s.Update.Checked
	waitFor(t, app, "two looks more", func(s State) bool { return s.Update.Checked.After(first.Add(2 * DefaultUpdateMinutes * app.minute)) })
	if n := log.count("the page cannot be asked for its version"); n != 1 {
		t.Errorf("a page that is away is logged %d times", n)
	}

	// the page is newer: downloaded, and put in place after the next run of the sync
	e.page(t, app, "0.3.3")
	waitFor(t, app, "the download", func(s State) bool {
		return s.Update.Ready && s.Update.Available == "0.3.3" && s.Update.CheckError == ""
	})
	if got := program(t, exe); got != "the old program" {
		t.Errorf("put in place in the middle of things: %q", got)
	}
	app.SyncNow()
	waitFor(t, app, "the new program", func(State) bool { return win.restarted() == 1 })
	if got := program(t, exe); got != "0.3.3" {
		t.Errorf("the program after the update: %q", got)
	}
}

func TestWithoutTheAutomaticUpdateThePersonDecides(t *testing.T) {
	e := newPageEnv(t)
	app, exe, win, log := e.updatingApp(t)
	e.page(t, app, "0.3.3")
	app.set.UpdateMinutes = 0
	app.Start()
	// before the sync is set up nothing keeps an update from being put in place: here it waits for the person all the same
	if err := app.CheckUpdate(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, "the download before the set up", func(s State) bool { return s.Update.Ready && !s.Update.Checking })
	if got := program(t, exe); got != "the old program" || win.restarted() != 0 {
		t.Fatalf("put in place before the set up: %q, %d restarts", got, win.restarted())
	}
	app.upd.mu.Lock() // as if nobody had asked yet
	app.upd.state, app.upd.next = UpdateState{}, ""
	app.upd.mu.Unlock()
	start(t, app, nil) // a choice that does not name it leaves it off

	// a newer page: it is neither downloaded nor looked for, however long it takes
	time.Sleep(3 * DefaultUpdateMinutes * app.minute)
	if s := app.State(); !s.Update.Checked.IsZero() || s.Update.Available != "" || s.Update.Auto || *s.Settings.UpdateMinutes != 0 {
		t.Fatalf("with the update off: %+v", s.Update)
	}
	// the page is still asked what it offers, now and then (here every 600 ms)
	if n := e.hellos.Load(); n > 10 {
		t.Errorf("with the update off the page was asked %d times", n)
	}
	e.cfg.Mail = &pageMail{}
	e.page(t, app, "0.3.3")
	waitFor(t, app, "what the page offers now", func(s State) bool { return s.Hello != nil && s.Hello.Notices })
	if log.count("the automatic update is off") != 1 {
		t.Error("the log does not say that the update is off")
	}

	// the person asks: downloaded and ready, but it waits, whatever the sync does
	if err := app.CheckUpdate(); err != nil {
		t.Fatal(err)
	}
	if s := app.State(); !s.Update.Checking && !s.Update.Ready {
		t.Errorf("right after the question: %+v", s.Update)
	}
	waitFor(t, app, "the download", func(s State) bool { return s.Update.Ready && s.Update.Available == "0.3.3" && !s.Update.Checking })
	last := app.State().Status.LastFinished
	app.SyncNow()
	waitFor(t, app, "a run", func(s State) bool { return s.Status.LastFinished.After(last) && s.Status.State == StateIdle })
	time.Sleep(50 * time.Millisecond)
	if got := program(t, exe); got != "the old program" || win.restarted() != 0 {
		t.Fatalf("put in place by itself: %q, %d restarts", got, win.restarted())
	}

	// meanwhile the page goes on, and the person asks again: the newest one counts
	e.page(t, app, "0.3.4")
	if err := app.CheckUpdate(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, "the newer download", func(s State) bool { return s.Update.Ready && s.Update.Available == "0.3.4" })
	// the page goes back to the version of this client: the download is dropped
	e.page(t, app, "0.3.2")
	if err := app.CheckUpdate(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, "nothing newer", func(s State) bool { return s.Update.Available == "" && s.Update.Page == "0.3.2" && !s.Update.Checking })
	if _, err := os.Stat(app.upd.nextPath()); err == nil || app.upd.ready() {
		t.Error("the download that the page no longer runs is still there")
	}

	// once more, and "restart now"
	e.page(t, app, "0.3.4")
	_ = app.CheckUpdate()
	waitFor(t, app, "the download", func(s State) bool { return s.Update.Ready })
	app.applyUpdate()
	if got := program(t, exe); got != "0.3.4" || win.restarted() != 1 {
		t.Errorf("after restart now: %q, %d restarts", got, win.restarted())
	}
}

func TestTheAutomaticUpdateIsSwitchedOffAndOn(t *testing.T) {
	e := newPageEnv(t)
	app, exe, win, _ := e.updatingApp(t)
	e.page(t, app, "0.3.2")
	app.Start()
	start(t, app, minutes(0))
	if s, _ := LoadSettings(app.opt.Dirs); s.UpdateMinutes != 0 {
		t.Errorf("saved: %d", s.UpdateMinutes)
	}
	before := waitFor(t, app, "a look that had begun before", func(s State) bool { return !s.Update.Checking }).Update.Checked
	e.page(t, app, "0.3.3")
	time.Sleep(3 * DefaultUpdateMinutes * app.minute)
	if u := app.State().Update; !u.Checked.Equal(before) || u.Available != "" {
		t.Errorf("switched off it looks: %+v", u)
	}
	// on again: it looks at once, not after the minutes of the setting (here 14 seconds)
	if err := app.StartSync(Choices{MailboxName: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone, UpdateMinutes: minutes(1440)}); err != nil {
		t.Fatal(err)
	}
	on := time.Now()
	waitFor(t, app, "the download", func(s State) bool { return s.Update.Ready || win.restarted() > 0 })
	app.SyncNow()
	waitFor(t, app, "the new program", func(State) bool { return win.restarted() == 1 })
	if d := time.Since(on); d > 10*time.Second {
		t.Errorf("switched on, it looked after %s only", d)
	}
	if got := program(t, exe); got != "0.3.3" {
		t.Errorf("the program after the update: %q", got)
	}
}

func TestAnotherTimeBetweenTwoLooksCountsAtOnce(t *testing.T) {
	e := newPageEnv(t)
	app, _, _, log := e.updatingApp(t)
	e.page(t, app, "0.3.2")
	app.Start()
	start(t, app, minutes(1440)) // 14 seconds here
	first := waitFor(t, app, "the first look", func(s State) bool { return !s.Update.Checked.IsZero() }).Update.Checked
	time.Sleep(20 * app.minute)
	if u := app.State().Update; !u.Checked.Equal(first) {
		t.Fatalf("it looked again after %s", u.Checked.Sub(first))
	}
	start(t, app, minutes(10))
	s := waitFor(t, app, "the next look", func(s State) bool { return s.Update.Checked.After(first) })
	if d := s.Update.Checked.Sub(first); d > 10*time.Second {
		t.Errorf("with the shorter time it looked again after %s", d)
	}
	// at the start (10), and at each change: not at every look
	if a, b := log.count("every_minutes=1440"), log.count("every_minutes=10"); a != 1 || b != 2 {
		t.Errorf("the log says 1440 minutes %d times and 10 minutes %d times", a, b)
	}
}

func TestSomebodyWhoIsNotSignedInHasNoUpdateToLookFor(t *testing.T) {
	a := newTestApp(t)
	a.upd = newUpdater(filepath.Join(t.TempDir(), "maillens.exe"), "0.3.2", a.log)
	if err := a.CheckUpdate(); !errors.Is(err, ErrSignedOut) || a.State().Update.Checking {
		t.Errorf("%v %+v", err, a.State().Update)
	}
}

func TestAnUpdateThatIsReadyIsNotDownloadedAgain(t *testing.T) {
	e := newPageEnv(t)
	exe := filepath.Join(t.TempDir(), "maillens.exe")
	u := newUpdater(exe, "0.3.2", slog.New(slog.DiscardHandler))
	runs := 0
	u.verify = func(context.Context, string) (string, error) { runs++; return "maillens 9.9.9", nil }
	for range 3 {
		u.check(context.Background(), e.client("JANE01"), ingest.Hello{Version: "9.9.9"})
	}
	if runs != 1 || !u.ready() {
		t.Errorf("downloaded %d times, ready %v", runs, u.ready())
	}
}

func TestADownloadThatFailsIsTriedAgainAndLoggedOnce(t *testing.T) {
	var mu sync.Mutex
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		asked++
		mu.Unlock()
		w.Header().Set(ingest.VersionHeader, "9.9.8") // not what the page said
	}))
	defer srv.Close()
	log := &logBuffer{}
	u := newUpdater(filepath.Join(t.TempDir(), "maillens.exe"), "0.3.2", slog.New(slog.NewTextHandler(log, nil)))
	r := NewRemote(srv.URL, "PC", "0.3.2", "en")
	for range 3 {
		u.check(context.Background(), r, ingest.Hello{Version: "9.9.9"})
	}
	if asked != 3 || log.count("cannot be downloaded") != 1 || u.State().Error == "" || u.State().Available != "9.9.9" {
		t.Errorf("asked %d times, logged %d times: %+v", asked, log.count("cannot be downloaded"), u.State())
	}
	// the page went back: the failure is over, and a new one is logged again
	u.check(context.Background(), r, ingest.Hello{Version: "0.3.2"})
	if st := u.State(); st.Error != "" || st.Available != "" {
		t.Errorf("after the page went back: %+v", st)
	}
	u.check(context.Background(), r, ingest.Hello{Version: "9.9.9"})
	if log.count("cannot be downloaded") != 2 {
		t.Error("a new failure is not logged")
	}
}
