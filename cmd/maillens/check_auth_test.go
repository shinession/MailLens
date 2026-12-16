package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"

	"maillens/internal/config"
	"maillens/internal/dashapi"
)

// report collects the rows of a check.
type report struct{ rows []string }

func (r *report) row(label, status, detail string) {
	r.rows = append(r.rows, fmt.Sprintf("%s|%s|%s", label, status, detail))
}

func (r *report) text() string { return strings.Join(r.rows, "\n") }

// has says whether a row of the label has the status.
func (r *report) has(label, status string) bool {
	for _, x := range r.rows {
		if strings.HasPrefix(x, label+"|"+status+"|") {
			return true
		}
	}
	return false
}

func (r *report) detail(label string) string {
	for _, x := range r.rows {
		if strings.HasPrefix(x, label+"|") {
			return strings.SplitN(x, "|", 3)[2]
		}
	}
	return ""
}

func TestWithoutASignInTheCheckSaysSoAndFailsNothing(t *testing.T) {
	var r report
	cfg := config.Default()
	cfg.Auth.Enabled = false
	if !checkAuth(context.Background(), &cfg, r.row) || !r.has("sign-in", "ok") || len(r.rows) != 1 {
		t.Errorf("%s", r.text())
	}
	if !strings.Contains(r.detail("sign-in"), "this computer only") {
		t.Errorf("the row says who can open the page: %s", r.detail("sign-in"))
	}
}

type fakeCounter struct {
	n   int
	err error
	got string
}

func (f *fakeCounter) ActiveWithEmail(_ context.Context, email string) (int, error) {
	f.got = email
	return f.n, f.err
}

func TestTheOwnerMustHaveAnActiveAccount(t *testing.T) {
	auth := config.Auth{OwnerEmail: "owner@example.com", Users: config.Users{Host: "db.internal", Port: 5432, Database: "Auth", Table: "T_USER_ALL"}}
	for _, c := range []struct {
		name   string
		n      int
		err    error
		ok     bool
		status string
		says   string
	}{
		{"one account", 1, nil, true, "ok", "is the administrator"},
		{"nobody", 0, nil, false, "FAILED", "nobody would be the administrator"},
		{"two accounts", 2, nil, true, "warn", "2 active accounts"},
		{"the table cannot be read", 0, errors.New("relation does not exist"), false, "FAILED", "relation does not exist"},
	} {
		var r report
		f := &fakeCounter{n: c.n, err: c.err}
		if got := checkOwner(context.Background(), f, auth, r.row); got != c.ok || !r.has("accounts", c.status) || !strings.Contains(r.detail("accounts"), c.says) {
			t.Errorf("%s: %v\n%s", c.name, got, r.text())
		}
		if f.got != "owner@example.com" {
			t.Errorf("%s: the counter was asked about %q", c.name, f.got)
		}
		if strings.Contains(r.text(), "owner@example.com") {
			t.Errorf("%s: the report must not print the address:\n%s", c.name, r.text())
		}
	}
}

// fakeDash answers like the Dash application: 202 for the question of the check when the signature is right.
func fakeDash(t *testing.T, salt string, status int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != dashapi.Signature(salt, time.Now()) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/api"
}

func TestTheCheckAsksTheDashApplication(t *testing.T) {
	for _, c := range []struct {
		name   string
		salt   string // what the check is configured with
		status int
		ok     bool
		says   string
	}{
		{"right salt", "salt-3", http.StatusAccepted, true, "accepts the signature"},
		{"right salt and an answer of 200", "salt-3", http.StatusOK, true, "accepts the signature"},
		{"wrong salt", "another", http.StatusAccepted, false, "auth.dash_api_salt"},
		{"an older application", "salt-3", http.StatusNoContent, false, "auth.dash_api_url"},
	} {
		var r report
		a := config.Auth{DashAPIURL: fakeDash(t, "salt-3", c.status), DashAPISalt: c.salt}
		if got := checkDashAPI(context.Background(), a, r.row); got != c.ok || !strings.Contains(r.detail("Dash API"), c.says) {
			t.Errorf("%s: %v\n%s", c.name, got, r.text())
		}
		if c.ok != r.has("Dash API", "ok") {
			t.Errorf("%s: %s", c.name, r.text())
		}
	}
	var r report
	if checkDashAPI(context.Background(), config.Auth{DashAPIURL: "http://127.0.0.1:1/api", DashAPISalt: "x"}, r.row) || !r.has("Dash API", "FAILED") {
		t.Errorf("an address that cannot be reached: %s", r.text())
	}
}

// pythonSSOPending is zlib.compress(pickle.dumps({'status': 'pending'})) made by Python 3.12, which is what the sign-on
// service answers for a token it does not know.
const pythonSSOPending = "789c6b60992ace0001b5537ad88a4b124b4a8ba7f4b017a4e6a564e6a54f29d603009bff0ab9"

func fakeSignOn(t *testing.T, salt string, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != dashapi.SSOSignature(salt, time.Now()) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(status)
		raw, _ := hex.DecodeString(body)
		_, _ = w.Write(raw)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestTheCheckAsksTheSignOnService(t *testing.T) {
	var r report
	if !checkSSO(context.Background(), config.Auth{}, r.row) || !r.has("Windows SSO", "ok") || !strings.Contains(r.detail("Windows SSO"), "off") {
		t.Errorf("no sign-on service set: %s", r.text())
	}

	r = report{}
	a := config.Auth{SSOServer: fakeSignOn(t, "salt-2", http.StatusOK, pythonSSOPending), SSOSalt: "salt-2"}
	if !checkSSO(context.Background(), a, r.row) || !r.has("Windows SSO", "ok") {
		t.Errorf("a service that answers pending: %s", r.text())
	}

	r = report{}
	a.SSOSalt = "wrong"
	if checkSSO(context.Background(), a, r.row) || !r.has("Windows SSO", "FAILED") || !strings.Contains(r.detail("Windows SSO"), "auth.sso_salt") {
		t.Errorf("a wrong salt is named: %s", r.text())
	}

	r = report{}
	a = config.Auth{SSOServer: fakeSignOn(t, "salt-2", http.StatusOK, hex.EncodeToString([]byte("<html>not the service</html>"))), SSOSalt: "salt-2"}
	if checkSSO(context.Background(), a, r.row) || !r.has("Windows SSO", "FAILED") || !strings.Contains(r.detail("Windows SSO"), "auth.sso_server") {
		t.Errorf("something that is not the service: %s", r.text())
	}

	r = report{}
	if checkSSO(context.Background(), config.Auth{SSOServer: "http://127.0.0.1:1", SSOSalt: "x"}, r.row) || !r.has("Windows SSO", "FAILED") {
		t.Errorf("an address that cannot be reached: %s", r.text())
	}
	r = report{}
	if checkSSO(context.Background(), config.Auth{SSOServer: "http://127.0.0.1:1", SSOSalt: ""}, r.row) || !r.has("Windows SSO", "FAILED") || !strings.Contains(r.detail("Windows SSO"), "auth.sso_salt") {
		t.Errorf("a missing salt: %s", r.text())
	}
}

func TestTheCheckAsksTheSignOnServiceWithTheKey(t *testing.T) {
	const key = "sso_the-key-of-maillens"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/sso/api/result" {
			t.Errorf("asked %s", req.URL.Path)
		}
		if req.Header.Get("Authorization") != "Bearer "+key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"status":"pending"}`))
	}))
	defer srv.Close()
	var r report
	if !checkSSO(context.Background(), config.Auth{SSOServer: srv.URL, SSOKey: key, SSOSalt: "not used"}, r.row) || !r.has("Windows SSO", "ok") || !strings.Contains(r.detail("Windows SSO"), "auth.sso_key") {
		t.Errorf("the right key: %s", r.text())
	}
	r = report{}
	if checkSSO(context.Background(), config.Auth{SSOServer: srv.URL, SSOKey: "sso_another-key-entirely"}, r.row) || !r.has("Windows SSO", "FAILED") ||
		!strings.Contains(r.detail("Windows SSO"), "auth.sso_key") || strings.Contains(r.text(), "another-key") {
		t.Errorf("a wrong key is named, never shown: %s", r.text())
	}
}

func TestTheCheckConnectsToRedisOrSaysTheSessionsAreInMemory(t *testing.T) {
	var r report
	if !checkSessionStore(context.Background(), config.Auth{}, r.row) || !r.has("Redis", "warn") || !strings.Contains(r.detail("Redis"), "memory") {
		t.Errorf("no host: %s", r.text())
	}

	mr := miniredis.RunT(t)
	host, portText, _ := net.SplitHostPort(mr.Addr())
	port, _ := strconv.Atoi(portText)
	r = report{}
	a := config.Auth{Redis: config.Redis{Host: host, Port: port}}
	if !checkSessionStore(context.Background(), a, r.row) || !r.has("Redis", "ok") {
		t.Errorf("a running server: %s", r.text())
	}

	r = report{}
	mr.RequireAuth("s3cret")
	a.Redis.Password = "not-that"
	if checkSessionStore(context.Background(), a, r.row) || !r.has("Redis", "FAILED") {
		t.Errorf("a wrong password: %s", r.text())
	}
	if strings.Contains(r.text(), "not-that") || strings.Contains(r.text(), "s3cret") {
		t.Errorf("a password must not be printed: %s", r.text())
	}

	r = report{}
	mr.Close()
	a.Redis.Password = ""
	if checkSessionStore(context.Background(), a, r.row) || !r.has("Redis", "FAILED") {
		t.Errorf("a server that is gone: %s", r.text())
	}
}

func TestTheCheckGoesThroughWhenTheSignInIsOnAndEverythingAnswers(t *testing.T) {
	// the account database is the only part that needs PostgreSQL, so an unreachable one must fail the whole check
	// without stopping the others from reporting
	var r report
	cfg := config.Default()
	cfg.Auth.Enabled = true
	cfg.Auth.OwnerEmail = "owner@example.com"
	cfg.Auth.DashAPIURL = fakeDash(t, "salt-3", http.StatusAccepted)
	cfg.Auth.DashAPISalt = "salt-3"
	cfg.Auth.Users = config.Users{Host: "127.0.0.1", Port: 1, Database: "Auth", User: "u", Password: "pw-of-the-table", SSLMode: "disable", Table: "T_USER_ALL"}
	if checkAuth(context.Background(), &cfg, r.row) {
		t.Errorf("an account database that cannot be reached fails the check:\n%s", r.text())
	}
	for _, label := range []string{"sign-in", "accounts", "Dash API", "Windows SSO", "Redis"} {
		if r.detail(label) == "" {
			t.Errorf("no row for %s:\n%s", label, r.text())
		}
	}
	if !r.has("accounts", "FAILED") || !r.has("Dash API", "ok") || !r.has("Windows SSO", "ok") || !r.has("Redis", "warn") {
		t.Errorf("each part reports for itself:\n%s", r.text())
	}
	if strings.Contains(r.text(), "pw-of-the-table") || strings.Contains(r.text(), "owner@example.com") {
		t.Errorf("neither a password nor an address is printed:\n%s", r.text())
	}
}
