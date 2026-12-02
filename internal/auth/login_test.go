package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/access"
	"maillens/internal/i18n"
)

type fakeDirectory struct {
	mu          sync.Mutex
	accounts    map[string]string // account typed -> password
	people      map[string]Identity
	unavailable bool
	noEE        map[string]bool
	logins      int
}

func newFakeDirectory() *fakeDirectory {
	return &fakeDirectory{
		accounts: map[string]string{"AB12C34": "s3cret-pw", "ann@example.com": "ann-pw", "NOEE01": "pw"},
		people:   map[string]Identity{"AB12C34": {EE: "AB12C34", Name: "Test User"}, "ann@example.com": {EE: "AN01A01", Name: "Ann Lee"}, "AN01A01": {EE: "AN01A01", Name: "Ann Lee"}},
		noEE:     map[string]bool{"NOEE01": true},
	}
}

func (d *fakeDirectory) Login(_ context.Context, user, password string) (Identity, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.logins++
	if d.unavailable {
		return Identity{}, fmt.Errorf("%w: down", ErrUnavailable)
	}
	if pw, ok := d.accounts[user]; !ok || pw != password {
		return Identity{}, ErrInvalidCredentials
	}
	if d.noEE[user] {
		return Identity{}, ErrNoEmployeeCode
	}
	return d.people[user], nil
}

func (d *fakeDirectory) Identify(_ context.Context, ee string) (Identity, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.unavailable {
		return Identity{}, fmt.Errorf("%w: down", ErrUnavailable)
	}
	if id, ok := d.people[ee]; ok {
		return id, nil
	}
	return Identity{}, ErrInvalidCredentials
}

// fakeAuthorizer is the table of accounts: who is active, and whether the person is the owner of the mailbox.
type fakeAuthorizer struct {
	mu          sync.Mutex
	people      map[string]access.Principal
	unavailable bool
	asked       int
}

func newFakeAuthorizer() *fakeAuthorizer {
	return &fakeAuthorizer{people: map[string]access.Principal{
		"AB12C34": {EE: "AB12C34", Name: "Test User", Email: "test.user@example.com"},
		"AN01A01": {EE: "AN01A01", Name: "Ann Lee", Email: "ann@example.com", Admin: true},
	}}
}

func (a *fakeAuthorizer) Resolve(_ context.Context, ee string) (access.Principal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked++
	if a.unavailable {
		return access.Principal{}, fmt.Errorf("the table of accounts is down")
	}
	if p, ok := a.people[ee]; ok {
		return p, nil
	}
	return access.Principal{}, access.ErrNoAccount
}

func (a *fakeAuthorizer) remove(ee string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.people, ee)
}

func (a *fakeAuthorizer) put(p access.Principal) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.people[p.EE] = p
}

type fakeSSO struct {
	mu          sync.Mutex
	results     map[string]SSOResult
	unavailable bool
	unreadable  bool
	asked       int
}

func (f *fakeSSO) LoginURL(token string) string {
	return "http://sso.example/sso/api/login?token=" + token
}

func (f *fakeSSO) Result(_ context.Context, token string) (SSOResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	switch {
	case f.unavailable:
		return SSOResult{}, fmt.Errorf("%w: down", ErrUnavailable)
	case f.unreadable:
		return SSOResult{}, ErrInvalidCredentials
	}
	if r, ok := f.results[token]; ok {
		return r, nil
	}
	return SSOResult{}, ErrSSOPending
}

func (f *fakeSSO) set(token string, r SSOResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.results == nil {
		f.results = map[string]SSOResult{}
	}
	f.results[token] = r
}

type rig struct {
	t    *testing.T
	svc  *Service
	mux  http.Handler
	dir  *fakeDirectory
	sso  *fakeSSO
	az   *fakeAuthorizer
	logs *bytes.Buffer
	now  time.Time
}

func (r *rig) clock() time.Time { return r.now }

func newRig(t *testing.T, mutate func(*Settings)) *rig {
	t.Helper()
	r := &rig{t: t, dir: newFakeDirectory(), sso: &fakeSSO{}, az: newFakeAuthorizer(), logs: &bytes.Buffer{}, now: time.Unix(1700000000, 0)}
	set := Settings{
		BasePath: "/maillens", Now: r.clock,
		Log:       slog.New(slog.NewTextHandler(r.logs, nil)),
		Directory: r.dir, Authorizer: r.az, PasswordLogin: true, SSO: r.sso, SSORequireSameIP: true,
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
	}
	if mutate != nil {
		mutate(&set)
	}
	r.svc = NewService(set)
	mux := http.NewServeMux()
	r.svc.Mount(mux)
	mux.Handle("GET /maillens/api/me", r.svc.Require(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p, _ := access.PrincipalFrom(req.Context())
		_, _ = w.Write([]byte(fmt.Sprintf("%s|%s|%v", p.EE, p.Name, p.Admin)))
	})))
	mux.Handle("POST /maillens/api/change", r.svc.Require(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	mux.Handle("GET /maillens/page", r.svc.RequirePage(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		p, _ := access.PrincipalFrom(req.Context())
		_, _ = w.Write([]byte("page of " + p.EE))
	})))
	r.mux = i18n.Middleware(mux)
	return r
}

// post sends a JSON request the way the page does: from the browser at 198.51.100.7, with the header of the page's
// own script.
func (r *rig) post(path string, body any, mutate ...func(*http.Request)) *httptest.ResponseRecorder {
	r.t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/maillens"+path, bytes.NewReader(raw))
	req.RemoteAddr = "198.51.100.7:50000"
	req.Host = "mail.example"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Requested-With", "maillens")
	for _, m := range mutate {
		m(req)
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

func fromIP(ip string) func(*http.Request) {
	return func(q *http.Request) { q.RemoteAddr = ip + ":50000" }
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("not JSON: %q", rec.Body.String())
	}
	return m
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "maillens_session" && c.Value != "" {
			return c
		}
	}
	return nil
}

func (r *rig) me(c *http.Cookie) string {
	req := httptest.NewRequest(http.MethodGet, "/maillens/api/me", nil)
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return fmt.Sprintf("%d %s", rec.Code, rec.Body.String())
}

func TestPasswordLoginStartsASession(t *testing.T) {
	r := newRig(t, nil)
	rec := r.post("/auth/login", map[string]string{"username": " AB12C34 ", "password": "s3cret-pw", "next": "/maillens/"})
	if rec.Code != 200 {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	if got := decode(t, rec); got["ok"] != true || got["next"] != "/maillens/" {
		t.Errorf("answer %v", got)
	}
	c := sessionCookie(rec)
	if c == nil || !c.HttpOnly || c.Path != "/maillens/" || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie %+v", c)
	}
	if got := r.me(c); got != "200 AB12C34|Test User|false" {
		t.Errorf("the session is the identity of the directory: %q", got)
	}
}

func TestPasswordLoginByEmailUsesTheEmployeeCodeOfTheAccount(t *testing.T) {
	r := newRig(t, nil)
	rec := r.post("/auth/login", map[string]string{"username": "ann@example.com", "password": "ann-pw"})
	if rec.Code != 200 || r.me(sessionCookie(rec)) != "200 AN01A01|Ann Lee|true" {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestPasswordLoginNextIsNeverAnOpenRedirect(t *testing.T) {
	r := newRig(t, nil)
	for _, next := range []string{"https://evil.example/", "//evil.example", "/elsewhere", "/maillens/../x"} {
		rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw", "next": next}, fromIP("198.51.100."+fmt.Sprint(len(next)+10)))
		if got := decode(t, rec)["next"]; got != "/maillens/" {
			t.Errorf("next=%q answered %v", next, got)
		}
	}
}

func TestPasswordLoginWrongPasswordIsRefusedInTheLanguageOfTheRequest(t *testing.T) {
	r := newRig(t, nil)
	rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "nope"})
	got := decode(t, rec)
	if rec.Code != 401 || got["code"] != "invalid" || got["error"] != "Invalid account or password." || sessionCookie(rec) != nil {
		t.Errorf("%d %v", rec.Code, got)
	}
	rec = r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "nope"}, func(q *http.Request) { q.Header.Set("Accept-Language", "zh-CN,zh;q=0.9") })
	if got := decode(t, rec); got["error"] != "账号或密码不正确。" {
		t.Errorf("the message follows the language: %v", got)
	}
	// an unknown account looks exactly like a wrong password
	rec = r.post("/auth/login", map[string]string{"username": "NOBODY", "password": "x"})
	if rec.Code != 401 || decode(t, rec)["code"] != "invalid" {
		t.Errorf("unknown account: %d %s", rec.Code, rec.Body.String())
	}
}

func TestLoginEndpointsRefuseRequestsThatDoNotComeFromThePage(t *testing.T) {
	r := newRig(t, nil)
	body := map[string]string{"username": "AB12C34", "password": "s3cret-pw"}
	cases := map[string]func(*http.Request){
		"without the header":  func(q *http.Request) { q.Header.Del("X-Requested-With") },
		"another header":      func(q *http.Request) { q.Header.Set("X-Requested-With", "XMLHttpRequest") },
		"marked cross-site":   func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") },
		"another origin host": func(q *http.Request) { q.Header.Set("Origin", "http://evil.example") },
		"a broken origin":     func(q *http.Request) { q.Header.Set("Origin", "http://%zz") },
	}
	for name, mutate := range cases {
		rec := r.post("/auth/login", body, mutate)
		if rec.Code != 403 || decode(t, rec)["code"] != "forbidden" || sessionCookie(rec) != nil {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if r.dir.logins != 0 {
		t.Errorf("the directory was asked %d times for refused requests", r.dir.logins)
	}
	// the same host with another port is the same site for the browser, and a proxy may drop the port from Host
	for _, origin := range []string{"http://mail.example", "http://mail.example:8080", "HTTP://MAIL.EXAMPLE"} {
		if rec := r.post("/auth/login", body, func(q *http.Request) { q.Header.Set("Origin", origin) }, fromIP("198.51.100."+fmt.Sprint(len(origin)))); rec.Code != 200 {
			t.Errorf("origin %q: %d %s", origin, rec.Code, rec.Body.String())
		}
	}
}

func TestPasswordLoginSwitchedOff(t *testing.T) {
	for name, mutate := range map[string]func(*Settings){
		"login_password false": func(s *Settings) { s.PasswordLogin = false },
		"no directory":         func(s *Settings) { s.Directory = nil },
	} {
		r := newRig(t, mutate)
		if rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}); rec.Code != 404 {
			t.Errorf("%s: %d", name, rec.Code)
		}
		if r.svc.PasswordEnabled() {
			t.Errorf("%s: PasswordEnabled must be false", name)
		}
	}
}

func TestPasswordLoginRejectsMalformedRequests(t *testing.T) {
	r := newRig(t, nil)
	for name, body := range map[string]any{
		"empty":          map[string]string{},
		"no password":    map[string]string{"username": "AB12C34"},
		"blank username": map[string]string{"username": "   ", "password": "x"},
		"huge username":  map[string]string{"username": strings.Repeat("a", 500), "password": "x"},
		"huge password":  map[string]string{"username": "AB12C34", "password": strings.Repeat("a", 500)},
		"not an object":  []int{1},
	} {
		if rec := r.post("/auth/login", body); rec.Code != 400 || decode(t, rec)["code"] != "bad_request" {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if r.dir.logins != 0 {
		t.Errorf("malformed requests must not reach the directory (%d)", r.dir.logins)
	}
}

func TestPasswordLoginDirectoryDownIsNotBlamedOnTheAccount(t *testing.T) {
	r := newRig(t, nil)
	r.dir.unavailable = true
	body := map[string]string{"username": "AB12C34", "password": "s3cret-pw"}
	// more attempts than an account is allowed, each from another address: while the directory is down none of them
	// is counted against the account
	for i := 0; i < maxAccountAttempts+2; i++ {
		rec := r.post("/auth/login", body, fromIP(fmt.Sprintf("198.51.100.%d", 20+i)))
		if rec.Code != 503 || decode(t, rec)["code"] != "unavailable" {
			t.Fatalf("attempt %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	r.dir.unavailable = false
	if rec := r.post("/auth/login", body, fromIP("198.51.100.99")); rec.Code != 200 {
		t.Errorf("the account was blamed for the outage: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPasswordLoginAccountWithoutEmployeeCode(t *testing.T) {
	r := newRig(t, nil)
	rec := r.post("/auth/login", map[string]string{"username": "NOEE01", "password": "pw"})
	if rec.Code != 403 || decode(t, rec)["code"] != "no_employee_code" || sessionCookie(rec) != nil {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestPasswordLoginThrottlesTheAddress(t *testing.T) {
	r := newRig(t, nil)
	bad := map[string]string{"username": "AB12C34", "password": "wrong"}
	for i := 0; i < maxLoginAttempts; i++ {
		if rec := r.post("/auth/login", map[string]string{"username": fmt.Sprintf("guess%d", i), "password": "x"}); rec.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	rec := r.post("/auth/login", bad)
	if rec.Code != 429 || decode(t, rec)["code"] != "throttled" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("the sixth attempt of one address: %d %s", rec.Code, rec.Body.String())
	}
	// even the right password does not pass while the address is blocked, and the directory is not asked
	asked := r.dir.logins
	if rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}); rec.Code != 429 || r.dir.logins != asked {
		t.Errorf("blocked address: %d, directory asked %d times more", rec.Code, r.dir.logins-asked)
	}
	// another address is not affected
	if rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}, fromIP("198.51.100.200")); rec.Code != 200 {
		t.Errorf("another address: %d", rec.Code)
	}
	r.now = r.now.Add(loginWindow + time.Second)
	if rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}); rec.Code != 200 {
		t.Errorf("after the window: %d", rec.Code)
	}
}

func TestPasswordLoginThrottlesTheAccountAcrossAddresses(t *testing.T) {
	r := newRig(t, nil)
	for i := 0; i < maxAccountAttempts; i++ {
		rec := r.post("/auth/login", map[string]string{"username": "Ab12c34", "password": "wrong"}, fromIP(fmt.Sprintf("203.0.113.%d", i+1)))
		if rec.Code != 401 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	// the account is blocked for everybody now, whatever the case of the name, even from a fresh address
	rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}, fromIP("203.0.113.250"))
	if rec.Code != 429 {
		t.Errorf("the account must be blocked: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(r.logs.String(), "account_throttled") {
		t.Errorf("the log must say the account was throttled:\n%s", r.logs.String())
	}
}

func TestASuccessfulLoginForgetsTheFailuresOfTheAccount(t *testing.T) {
	r := newRig(t, nil)
	for i := 0; i < maxLoginAttempts-1; i++ {
		r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "wrong"})
	}
	if rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	// one slot of the address was given back and the account is clean again
	if rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "wrong"}); rec.Code != 401 {
		t.Errorf("%d", rec.Code)
	}
}

func TestLoginNeverWritesThePasswordOrTheTypedAccountToTheLog(t *testing.T) {
	r := newRig(t, nil)
	r.post("/auth/login", map[string]string{"username": "typed-by-mistake-hunter2", "password": "my-very-secret-password"})
	r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"})
	r.dir.unavailable = true
	r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "another-secret"}, fromIP("198.51.100.77"))
	logs := r.logs.String()
	for _, secret := range []string{"my-very-secret-password", "hunter2", "typed-by-mistake", "s3cret-pw", "another-secret"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log contains %q:\n%s", secret, logs)
		}
	}
	if !strings.Contains(logs, "acct=") || !strings.Contains(logs, "ee=AB12C34") {
		t.Errorf("the log should still say who and from where:\n%s", logs)
	}
}

func TestLogoutEndsTheSessionOfMailLensOnly(t *testing.T) {
	r := newRig(t, nil)
	rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"})
	c := sessionCookie(rec)

	// a cross-site form post cannot log somebody out
	req := httptest.NewRequest(http.MethodPost, "/maillens/auth/logout", nil)
	req.AddCookie(c)
	forged := httptest.NewRecorder()
	r.mux.ServeHTTP(forged, req)
	if forged.Code != 403 {
		t.Errorf("a logout without the header must be refused: %d", forged.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/maillens/auth/logout", nil)
	req.Header.Set("X-Requested-With", "maillens")
	req.AddCookie(c)
	out := httptest.NewRecorder()
	r.mux.ServeHTTP(out, req)
	if out.Code != 204 {
		t.Fatalf("logout: %d", out.Code)
	}
	var cleared bool
	for _, ck := range out.Result().Cookies() {
		if ck.Name == "maillens_session" && ck.MaxAge < 0 && ck.Path == "/maillens/" {
			cleared = true
		}
		if ck.Name != "maillens_session" {
			t.Errorf("logout must not touch other cookies, it set %q", ck.Name)
		}
	}
	if !cleared {
		t.Error("the session cookie must be cleared")
	}
	// server-side revocation: reusing the old cookie value must fail immediately
	if got := r.me(c); !strings.HasPrefix(got, "401 ") {
		t.Errorf("a logged-out session must be revoked server-side, got %q", got)
	}
	getReq := httptest.NewRequest(http.MethodGet, "/maillens/auth/logout", nil)
	get := httptest.NewRecorder()
	r.mux.ServeHTTP(get, getReq)
	if get.Code != http.StatusMethodNotAllowed {
		t.Errorf("a link must not log anybody out: %d", get.Code)
	}
}

func TestSessionAndLoginPath(t *testing.T) {
	r := newRig(t, nil)
	if _, ok := r.svc.Session(httptest.NewRequest(http.MethodGet, "/", nil)); ok {
		t.Error("no cookie, no session")
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "maillens_session", Value: "junk"})
	if _, ok := r.svc.Session(req); ok {
		t.Error("a damaged cookie is no session")
	}
	// a signed token of the form body.signature is no session id
	reqDotted := httptest.NewRequest(http.MethodGet, "/", nil)
	reqDotted.AddCookie(&http.Cookie{Name: "maillens_session", Value: "eyJ2IjoxLCJrIjoic3NvIn0.ghW8lk83KJwRpegIoEMuuL0Wk"})
	if _, ok := r.svc.Session(reqDotted); ok {
		t.Error("a dotted signed token must not be accepted as a session")
	}
	good, err := r.svc.IssueSession(context.Background(), User{EE: "AB12C34", Name: "N"})
	if err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: "maillens_session", Value: good})
	if u, ok := r.svc.Session(req); !ok || u.EE != "AB12C34" || u.Name != "N" {
		t.Errorf("%+v %v", u, ok)
	}
	// sliding expiration: activity at 20h refreshes the 24h TTL so it is still valid at 40h
	r.now = r.now.Add(20 * time.Hour)
	if u, ok := r.svc.Session(req); !ok || u.EE != "AB12C34" {
		t.Errorf("session should still be valid before 24h and slide: %+v %v", u, ok)
	}
	r.now = r.now.Add(20 * time.Hour)
	if u, ok := r.svc.Session(req); !ok || u.EE != "AB12C34" {
		t.Errorf("sliding session should stay alive across 20h+20h active gaps: %+v %v", u, ok)
	}
	// idle for >= 24h expires
	r.now = r.now.Add(25 * time.Hour)
	if _, ok := r.svc.Session(req); ok {
		t.Error("an idle session past 24h must expire")
	}
	if got := r.svc.LoginPath("/maillens/?a=1"); got != "/maillens/login?next=%2Fmaillens%2F%3Fa%3D1" {
		t.Errorf("%s", got)
	}
	if got := r.svc.LoginPath(""); got != "/maillens/login" {
		t.Errorf("%s", got)
	}
}

func TestSameOrigin(t *testing.T) {
	mk := func(host string, h map[string]string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Host = host
		for k, v := range h {
			r.Header.Set(k, v)
		}
		return r
	}
	cases := []struct {
		name string
		req  *http.Request
		want bool
	}{
		{"no origin (older browsers, scripts)", mk("a.example", nil), true},
		{"same host", mk("a.example", map[string]string{"Origin": "http://a.example"}), true},
		{"same host with port on one side", mk("a.example", map[string]string{"Origin": "http://a.example:8080"}), true},
		{"ipv6", mk("[::1]:8750", map[string]string{"Origin": "http://[::1]:8750"}), true},
		{"other host", mk("a.example", map[string]string{"Origin": "http://b.example"}), false},
		{"a host that only ends the same", mk("a.example", map[string]string{"Origin": "http://evil-a.example"}), false},
		{"cross-site fetch metadata", mk("a.example", map[string]string{"Sec-Fetch-Site": "cross-site"}), false},
		{"same-site fetch metadata", mk("a.example", map[string]string{"Sec-Fetch-Site": "same-origin"}), true},
		{"null origin", mk("a.example", map[string]string{"Origin": "null"}), false},
	}
	for _, c := range cases {
		if got := sameOrigin(c.req); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestPasswordLoginOfAnAccountThatTheTableDoesNotHold(t *testing.T) {
	r := newRig(t, nil)
	r.az.remove("AB12C34") // the password is right, but the table has no active account of the person
	rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"})
	got := decode(t, rec)
	if rec.Code != 403 || got["code"] != "no_access" || sessionCookie(rec) != nil {
		t.Fatalf("%d %v", rec.Code, got)
	}
	if !strings.Contains(r.logs.String(), "no_active_account") {
		t.Errorf("the refusal must be logged: %s", r.logs.String())
	}
	// a right password is not counted as a failure, so the address is not locked out by it
	for i := 0; i < maxLoginAttempts+2; i++ {
		if rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}); rec.Code != 403 {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
}

func TestPasswordLoginWhileTheTableOfAccountsIsDown(t *testing.T) {
	r := newRig(t, nil)
	r.az.unavailable = true
	rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"})
	if rec.Code != 503 || decode(t, rec)["code"] != "unavailable" || sessionCookie(rec) != nil {
		t.Errorf("an unreadable table is no answer, so nobody gets in: %d %s", rec.Code, rec.Body.String())
	}
}

func TestEveryRequestAsksTheTableOfAccountsAgain(t *testing.T) {
	r := newRig(t, nil)
	c := sessionCookie(r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}))
	if got := r.me(c); got != "200 AB12C34|Test User|false" {
		t.Fatal(got)
	}
	// the owner of the mailbox is the owner for as long as the table says so
	r.az.put(access.Principal{EE: "AB12C34", Name: "Test User", Email: "test.user@example.com", Admin: true})
	if got := r.me(c); got != "200 AB12C34|Test User|true" {
		t.Errorf("a change of the table counts for a session that exists: %q", got)
	}
	// a deactivated account loses its session at once, and the session is gone for good
	r.az.remove("AB12C34")
	if got := r.me(c); !strings.HasPrefix(got, "401 ") || !strings.Contains(got, `"code":"no_access"`) {
		t.Errorf("a deactivated account: %q", got)
	}
	r.az.put(access.Principal{EE: "AB12C34", Name: "Test User", Email: "test.user@example.com"})
	if got := r.me(c); !strings.HasPrefix(got, "401 ") || !strings.Contains(got, `"code":"login_required"`) {
		t.Errorf("an account that is active again does not get the old session back: %q", got)
	}
}

func TestRequireDoesNotLetAnybodyInWhenTheTableCannotBeRead(t *testing.T) {
	r := newRig(t, nil)
	c := sessionCookie(r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}))
	r.az.unavailable = true
	got := r.me(c)
	if !strings.HasPrefix(got, "503 ") || !strings.Contains(got, `"code":"unavailable"`) {
		t.Errorf("%q", got)
	}
	r.az.unavailable = false
	if got := r.me(c); got != "200 AB12C34|Test User|false" {
		t.Errorf("the session survives an outage of the table: %q", got)
	}
}

func TestRequireChecksTheHeaderOfARequestThatChangesSomething(t *testing.T) {
	r := newRig(t, nil)
	c := sessionCookie(r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}))
	do := func(mutate func(*http.Request)) int {
		req := httptest.NewRequest(http.MethodPost, "/maillens/api/change", strings.NewReader("{}"))
		req.AddCookie(c)
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := do(nil); code != http.StatusForbidden {
		t.Errorf("a POST without the header: %d", code)
	}
	if code := do(func(q *http.Request) { q.Header.Set("X-Requested-With", "maillens") }); code != http.StatusNoContent {
		t.Errorf("a POST of the page: %d", code)
	}
	if code := do(func(q *http.Request) {
		q.Header.Set("X-Requested-With", "maillens")
		q.Header.Set("Sec-Fetch-Site", "cross-site")
	}); code != http.StatusForbidden {
		t.Errorf("a cross-site POST: %d", code)
	}
}

func TestRequireAnswersAnAnonymousRequestInTheLanguageOfTheRequest(t *testing.T) {
	r := newRig(t, nil)
	req := httptest.NewRequest(http.MethodGet, "/maillens/api/me", nil)
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	if rec.Code != 401 || decode(t, rec)["error"] != "Login required." {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/maillens/api/me", nil)
	req.Header.Set("Accept-Language", "zh-CN")
	rec = httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	if rec.Code != 401 || decode(t, rec)["error"] != "需要登录。" {
		t.Errorf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestRequirePageSendsAVisitorToTheLoginPage(t *testing.T) {
	r := newRig(t, nil)
	get := func(c *http.Cookie, target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		if c != nil {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		return rec
	}
	rec := get(nil, "/maillens/page?x=1")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/maillens/login?next=%2Fmaillens%2Fpage%3Fx%3D1" {
		t.Errorf("no session: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	c := sessionCookie(r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}))
	if rec := get(c, "/maillens/page"); rec.Code != 200 || rec.Body.String() != "page of AB12C34" {
		t.Errorf("a person who is signed in: %d %q", rec.Code, rec.Body.String())
	}
	r.az.unavailable = true
	if rec := get(c, "/maillens/page"); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("the table cannot be read: %d", rec.Code)
	}
	r.az.unavailable = false
	r.az.remove("AB12C34")
	rec = get(c, "/maillens/page")
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "error=no_access") {
		t.Errorf("an account that is not active: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	var cleared bool
	for _, ck := range rec.Result().Cookies() {
		cleared = cleared || (ck.Name == "maillens_session" && ck.MaxAge < 0)
	}
	if !cleared {
		t.Error("the cookie of an account that is not active must be cleared")
	}
}

func TestPrincipalRefreshesTheCookieOfAPersonWhoIsSignedIn(t *testing.T) {
	r := newRig(t, nil)
	c := sessionCookie(r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}))
	req := httptest.NewRequest(http.MethodGet, "/maillens/login", nil)
	req.AddCookie(c)
	rec := httptest.NewRecorder()
	p, ok := r.svc.Principal(rec, req)
	if !ok || p.EE != "AB12C34" || sessionCookie(rec) == nil {
		t.Errorf("%+v %v %v", p, ok, sessionCookie(rec))
	}
	if _, ok := r.svc.Principal(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/maillens/login", nil)); ok {
		t.Error("nobody is signed in without a cookie")
	}
}
