package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/ingest"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/source/fake"
)

// mountAuth is the stand-in of the sign-in of the page: an account and the password "pw", and a Windows sign-in that
// says ok once the test says so. The session is a cookie with the employee code.
func (e *pageEnv) mountAuth(mux *http.ServeMux) {
	session := func(w http.ResponseWriter, ee string) {
		http.SetCookie(w, &http.Cookie{Name: "test_session", Value: ee, Path: "/maillens/"})
	}
	mux.HandleFunc("POST /maillens/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var b struct{ Username, Password string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		if _, ok := people[strings.ToUpper(b.Username)]; !ok || b.Password != "pw" || r.Header.Get("X-Requested-With") != "maillens" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":"The account or the password is wrong.","code":"bad_credentials"}`)
			return
		}
		session(w, strings.ToUpper(b.Username))
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("POST /maillens/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "test_session", Value: "", Path: "/maillens/", MaxAge: -1})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /maillens/auth/sso/start", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"token":"flow1","url":"http://sso.example.invalid/login?t=flow1"}`)
	})
	mux.HandleFunc("POST /maillens/auth/sso/poll", func(w http.ResponseWriter, r *http.Request) {
		if !e.ssoDone {
			_, _ = io.WriteString(w, `{"status":"pending"}`)
			return
		}
		session(w, "JANE01")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	})
}

type fakePlatform struct {
	mu        sync.Mutex
	opened    []string
	autostart bool
	folder    string
}

func (p *fakePlatform) OpenURL(u string) error {
	p.mu.Lock()
	p.opened = append(p.opened, u)
	p.mu.Unlock()
	return nil
}
func (p *fakePlatform) PickFolder(string) (string, error) { return p.folder, nil }
func (p *fakePlatform) SetAutostart(on bool, _ string) error {
	p.mu.Lock()
	p.autostart = on
	p.mu.Unlock()
	return nil
}
func (p *fakePlatform) DefaultLang() string { return "zh" }
func (p *fakePlatform) HostName() string    { return "PC-T" }

type fakeWindow struct {
	mu       sync.Mutex
	shown    int
	restarts int
}

func (f *fakeWindow) Show() {
	f.mu.Lock()
	f.shown++
	f.mu.Unlock()
}
func (f *fakeWindow) Hide() {}
func (f *fakeWindow) Quit() {}
func (f *fakeWindow) Restart() {
	f.mu.Lock()
	f.restarts++
	f.mu.Unlock()
}
func (f *fakeWindow) restarted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.restarts
}

// asked are the stores the last opening of the fake Outlook asked for.
var asked struct {
	sync.Mutex
	stores []string
}

func (e *pageEnv) app(t *testing.T, src source.Source, plat *fakePlatform) (*App, Dirs) {
	t.Helper()
	dir := t.TempDir()
	dirs := Dirs{Roaming: filepath.Join(dir, "roaming"), Local: filepath.Join(dir, "local")}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a, err := NewApp(ctx, Options{
		Version: "0.3.2", Dirs: dirs, Preset: e.srv.URL + "/maillens",
		Open: func(stores []string, _ *slog.Logger) (source.Source, error) {
			asked.Lock()
			asked.stores = append([]string(nil), stores...)
			asked.Unlock()
			return src, nil
		}, Platform: plat,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Stop)
	return a, dirs
}

// waitFor waits until the state of the app passes the test (at most 20 seconds).
func waitFor(t *testing.T, a *App, what string, ok func(State) bool) State {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		s := a.State()
		if ok(s) {
			return s
		}
		if time.Now().After(deadline) {
			b, _ := json.Marshal(s)
			t.Fatalf("%s: the state stays %s", what, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestTheClientSignsInSetsUpSyncsAndSignsOut(t *testing.T) {
	e := newPageEnv(t)
	ctx := context.Background()
	a1 := mailItem("e1", "Quarterly widgets", 1, "jane@example.com")
	a1.Meta.HasAttachments = true
	a1.Attachments = []fake.File{{Position: 1, FileName: "report.pdf", Data: []byte("%PDF invented")}}
	src := fake.New(mailbox(a1, mailItem("e2", "Lunch", 2, "jane@example.com")))
	plat := &fakePlatform{}
	app, dirs := e.app(t, src, plat)
	win := &fakeWindow{}
	app.SetUI(win)
	app.Start()

	s := app.State()
	if s.Phase != "login" || !s.Preset || s.Lang != "zh" || s.Server != e.srv.URL+"/maillens" {
		t.Fatalf("before the sign-in: %+v", s)
	}
	waitFor(t, app, "the hello", func(s State) bool { return s.Hello != nil && s.Hello.Clients && s.Hello.Server })
	if err := app.SignIn("jane01", "wrong"); err == nil || !strings.Contains(err.Error(), "wrong") {
		t.Errorf("a wrong password: %v", err)
	}
	if err := app.SignIn("bob01", "pw"); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("Bob, who may not: %v", err)
	}
	if err := app.SignIn(" jane01 ", "pw"); err != nil {
		t.Fatalf("Jane: %v", err)
	}
	s = app.State()
	if s.Phase != "setup" || s.Account["ee"] != "JANE01" || s.Settings.MailboxName != "Jane Doe" || s.Error != "" {
		t.Fatalf("after the sign-in: %+v", s)
	}
	// the token is in the settings, protected: not as it is
	raw, _ := os.ReadFile(filepath.Join(dirs.Roaming, "client.json"))
	if strings.Contains(string(raw), "mlc_") || !strings.Contains(string(raw), `"token"`) {
		t.Errorf("the settings hold the token as it is: %s", raw)
	}
	// the session of the sign-in was ended: the cookie is gone from the client
	jar := app.remote.hc.Jar.(*cookiejar.Jar)
	if len(jar.Cookies(mustURL(t, e.srv.URL+"/maillens/"))) != 0 {
		t.Error("the session of the sign-in is still in the client")
	}

	// the set up: refused choices, then the sync
	for name, c := range map[string]Choices{
		"no mode":               {Attachments: ingest.AttachNone},
		"a folder that is no":   {Mode: model.MailboxPrivate, Attachments: ingest.AttachFolder, Folder: "relative"},
		"nowhere for the files": {Mode: model.MailboxPrivate},
		"a mode the page lacks": {Mode: "public", Attachments: ingest.AttachNone},
	} {
		if err := app.StartSync(c); err == nil {
			t.Errorf("%s: started", name)
		}
	}
	if err := app.StartSync(Choices{MailboxName: "Jane's mail", Mode: model.MailboxPrivate, Attachments: ingest.AttachServer, Autostart: true, PST: true}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !plat.autostart {
		t.Error("the start with Windows was not set")
	}
	s = waitFor(t, app, "the first run", func(s State) bool { return s.Status != nil && s.Status.State == StateIdle && s.Status.Last != nil })
	asked.Lock()
	if strings.Join(asked.stores, ",") != "mailbox,pst" {
		t.Errorf("with the data files the run asks Outlook for %v", asked.stores)
	}
	asked.Unlock()
	if s.Phase != "running" || s.Status.Last.Added != 2 || s.Status.Last.Attachments != 1 || s.Mailbox == nil || s.Mailbox.Name != "Jane's mail" || s.Mailbox.Mode != model.MailboxPrivate {
		t.Errorf("after the first run: %+v %+v", s, s.Status.Last)
	}
	if st, err := e.clientIndex().Status(ctx, model.AllMail()); err != nil || st.Messages != 2 {
		t.Errorf("the index: %+v %v", st, err)
	}
	// new mail, and "sync now"
	src.Set(mailbox(a1, mailItem("e2", "Lunch", 2, "jane@example.com"), mailItem("e3", "Later", 3, "jane@example.com")))
	app.SyncNow()
	waitFor(t, app, "the run after sync now", func(s State) bool { return s.Status != nil && s.Status.Last != nil && s.Status.Last.Added == 1 })

	// the page takes the token back: the client asks for a sign-in again, and shows its window
	if _, err := e.conn.Exec(ctx, `UPDATE maillens_registry.client SET revoked_at = now()`); err != nil {
		t.Fatal(err)
	}
	e.cfg.Clients.Allowed = []string{"JANE01"} // a new page: no token cache
	e.start()
	app.mu.Lock()
	app.remote.base = e.srv.URL + "/maillens"
	app.mu.Unlock()
	app.SyncNow()
	s = waitFor(t, app, "the token taken back", func(s State) bool { return s.Phase == "login" })
	if s.Error == "" {
		t.Error("the window does not say why the sign-in is asked for again")
	}
	win.mu.Lock()
	shown := win.shown
	win.mu.Unlock()
	if shown == 0 {
		t.Error("the window was not shown")
	}
	// the choices stay for the next sign-in
	if s.Settings.MailboxName != "Jane's mail" || s.Settings.Attachments != ingest.AttachServer {
		t.Errorf("the choices after the token was taken back: %+v", s.Settings)
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestTheWindowsSignInAndTheSignOut(t *testing.T) {
	e := newPageEnv(t)
	plat := &fakePlatform{}
	app, _ := e.app(t, fake.New(mailbox()), plat)
	app.Start()
	if err := app.SSOStart(); err != nil {
		t.Fatal(err)
	}
	if len(plat.opened) != 1 || !strings.HasPrefix(plat.opened[0], "http://sso.example.invalid/") || !app.State().SSOWait {
		t.Fatalf("the browser: %v", plat.opened)
	}
	if st, err := app.SSOPoll(); err != nil || st != "pending" {
		t.Errorf("before the sign-in: %s %v", st, err)
	}
	e.ssoDone = true
	if st, err := app.SSOPoll(); err != nil || st != "ok" {
		t.Fatalf("the Windows sign-in: %s %v", st, err)
	}
	if s := app.State(); s.Phase != "setup" || s.Account["ee"] != "JANE01" || s.SSOWait {
		t.Errorf("after the Windows sign-in: %+v", s)
	}
	token := app.remote.bearer()
	plat.autostart = true
	if err := app.StartSync(Choices{Mode: model.MailboxShared, Attachments: ingest.AttachNone, Autostart: false, PST: false}); err != nil {
		t.Fatal(err)
	}
	if plat.autostart {
		t.Error("the start with Windows stays on when it was not chosen")
	}
	waitFor(t, app, "the first run", func(s State) bool { return s.Status != nil && s.Status.State == StateIdle })
	asked.Lock()
	stores := strings.Join(asked.stores, ",")
	asked.Unlock()
	if stores != "mailbox" {
		t.Errorf("without the data files the run asks Outlook for %q", stores)
	}
	app.SignOut()
	s := app.State()
	if s.Phase != "login" || s.Account != nil || plat.autostart {
		t.Errorf("after the sign-out: %+v autostart %v", s, plat.autostart)
	}
	// the token is no longer good on the page
	r := NewRemote(e.srv.URL+"/maillens", "PC-T", "0.3.2", "en")
	r.SetToken(token)
	if _, err := r.Mailbox(context.Background()); !errors.Is(err, ErrSignedOut) {
		t.Errorf("the token after the sign-out: %v", err)
	}
}

func TestThePageOfTheWindowLetsOnlyTheWindowIn(t *testing.T) {
	e := newPageEnv(t)
	app, _ := e.app(t, fake.New(mailbox()), &fakePlatform{})
	ui, err := NewUI(app)
	if err != nil {
		t.Fatal(err)
	}
	defer ui.Close()
	base := "http://" + ui.host
	plain := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(c *http.Client, method, path string, hdr map[string]string) int {
		req, _ := http.NewRequest(method, base+path, strings.NewReader("{}"))
		for k, v := range hdr {
			if k == "Host" {
				req.Host = v
			} else {
				req.Header.Set(k, v)
			}
		}
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if c := get(plain, "GET", "/api/state", nil); c != 403 {
		t.Errorf("without the secret: %d", c)
	}
	if c := get(plain, "GET", "/start?k=nope", nil); c != 403 {
		t.Errorf("a wrong secret: %d", c)
	}
	if c := get(plain, "GET", "/", nil); c != 403 {
		t.Errorf("the page without the secret: %d", c)
	}
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	resp, err := browser.Get(ui.StartURL())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "app.js") || resp.Request.URL.Query().Get("k") != "" {
		t.Errorf("the start: %d %s", resp.StatusCode, resp.Request.URL)
	}
	if c := get(browser, "GET", "/api/state", nil); c != 200 {
		t.Errorf("the state with the secret: %d", c)
	}
	if c := get(plain, "GET", "/api/state", map[string]string{"Cookie": uiCookie + "=" + ui.secret}); c != 200 {
		t.Errorf("the state with the secret as a header: %d", c)
	}
	if c := get(plain, "GET", "/api/state", map[string]string{"Cookie": uiCookie + "=x" + ui.secret}); c != 403 {
		t.Errorf("another secret: %d", c)
	}
	if c := get(browser, "POST", "/api/sync", nil); c != 403 {
		t.Errorf("a change without the header: %d", c)
	}
	if c := get(browser, "POST", "/api/sync", map[string]string{uiHeader: "1"}); c != 200 {
		t.Errorf("a change with the header: %d", c)
	}
	// another name for this computer (a site that makes its name point here): the secret is right, the Host is not
	if c := get(plain, "GET", "/api/state", map[string]string{"Host": "evil.example:80", "Cookie": uiCookie + "=" + ui.secret}); c != 403 {
		t.Errorf("another host: %d", c)
	}
}

func TestTheUpdateFollowsThePage(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.3.3", "0.3.2", true}, {"0.4.0", "0.3.9", true}, {"1.0.0", "0.9.9", true}, {"0.3.2", "0.3.2", false}, {"0.3.1", "0.3.2", false},
		{"0.3.10", "0.3.9", true}, {"x", "0.3.2", false}, {"0.3", "0.3.2", false}, {"v0.3.3", "0.3.2", true}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
	e := newPageEnv(t)
	ctx := context.Background()
	dir := t.TempDir()
	exe := filepath.Join(dir, "maillens.exe")
	if err := os.WriteFile(exe, []byte("the old program"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.program, []byte("the new program"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := e.client("JANE01")
	u := newUpdater(exe, "0.3.2", slog.New(slog.NewTextHandler(io.Discard, nil)))
	says := "maillens 9.9.9"
	u.verify = func(_ context.Context, path string) (string, error) {
		if b, _ := os.ReadFile(path); string(b) != "the new program" {
			return "", errors.New("not the download")
		}
		return says, nil
	}
	// a page that is not newer: nothing
	u.check(ctx, r, ingest.Hello{API: ingest.APIVersion, Version: "0.3.2"})
	if st := u.State(); st.Available != "" || u.ready() {
		t.Errorf("a page of the same version: %+v", st)
	}
	// a program that says another version is refused and left nowhere
	says = "maillens 9.9.8"
	u.check(ctx, r, ingest.Hello{API: ingest.APIVersion, Version: "9.9.9"})
	if st := u.State(); st.Error == "" || u.ready() {
		t.Errorf("a program of another version: %+v", st)
	}
	if _, err := os.Stat(u.nextPath()); err == nil {
		t.Error("the refused download was left next to the program")
	}
	// the program of the page, checked: it is put in place, the old one stays as .old until the next start
	says = "maillens 9.9.9"
	u.state = UpdateState{}
	u.check(ctx, r, ingest.Hello{API: ingest.APIVersion, Version: "9.9.9"})
	if !u.ready() {
		t.Fatalf("the update: %+v", u.State())
	}
	if err := u.apply(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(exe); string(b) != "the new program" {
		t.Errorf("the program after the update: %q", b)
	}
	if b, _ := os.ReadFile(exe + ".old"); string(b) != "the old program" {
		t.Errorf("the old program: %q", b)
	}
	// the next start cleans up
	newUpdater(exe, "9.9.9", slog.New(slog.NewTextHandler(io.Discard, nil)))
	if _, err := os.Stat(exe + ".old"); err == nil {
		t.Error("the old program is still there after the next start")
	}
}

func TestAProgramThatIsNotTheOneAnnouncedIsRefused(t *testing.T) {
	for name, hdr := range map[string]map[string]string{
		"another SHA-256": {ingest.VersionHeader: "9.9.9", ingest.SHA256Header: strings.Repeat("0", 64)},
		"another version": {ingest.VersionHeader: "9.9.8", ingest.SHA256Header: "sum"},
		"cut off":         {ingest.VersionHeader: "9.9.9", ingest.SHA256Header: "sum", "Content-Length": "100"},
	} {
		t.Run(name, func(t *testing.T) {
			body := []byte("the new program")
			sum := sha256.Sum256(body)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				for k, v := range hdr {
					if v == "sum" {
						v = hex.EncodeToString(sum[:])
					}
					w.Header().Set(k, v)
				}
				_, _ = w.Write(body)
			}))
			defer srv.Close()
			exe := filepath.Join(t.TempDir(), "maillens.exe")
			_ = os.WriteFile(exe, []byte("old"), 0o700)
			u := newUpdater(exe, "0.3.2", slog.New(slog.NewTextHandler(io.Discard, nil)))
			u.verify = func(context.Context, string) (string, error) { return "maillens 9.9.9", nil }
			r := NewRemote(srv.URL, "PC", "0.3.2", "en")
			u.check(context.Background(), r, ingest.Hello{API: ingest.APIVersion, Version: "9.9.9"})
			if u.ready() || u.State().Error == "" {
				t.Errorf("taken: %+v", u.State())
			}
			if _, err := os.Stat(u.nextPath()); err == nil {
				t.Error("the refused download is left next to the program")
			}
		})
	}
}
