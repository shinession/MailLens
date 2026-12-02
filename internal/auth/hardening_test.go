package auth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"maillens/internal/dashapi"
)

// Signing in again ends the session the browser still holds: it must not stay valid until it runs out.
func TestSigningInAgainEndsTheSessionTheBrowserHeld(t *testing.T) {
	r := newRig(t, nil)
	login := map[string]string{"username": "AB12C34", "password": "s3cret-pw"}
	old := sessionCookie(r.post("/auth/login", login))
	if old == nil || !strings.HasPrefix(r.me(old), "200") {
		t.Fatal("the first sign-in")
	}
	second := sessionCookie(r.post("/auth/login", login, func(q *http.Request) { q.AddCookie(old) }))
	if second == nil || second.Value == old.Value {
		t.Fatalf("a new sign-in gets a new session: %+v", second)
	}
	if got := r.me(old); !strings.HasPrefix(got, "401") {
		t.Errorf("the session of the first sign-in must be over: %q", got)
	}
	if got := r.me(second); got != "200 AB12C34|Test User|false" {
		t.Errorf("%q", got)
	}

	// and the same for the Windows sign-in
	token, _ := r.startSSO("198.51.100.7", "")
	r.now = r.now.Add(2 * time.Second)
	r.sso.set(token, okResult("198.51.100.7"))
	status, _, rec := r.pollSSO(token, "198.51.100.7", func(q *http.Request) { q.AddCookie(second) })
	if status != "ok" || sessionCookie(rec) == nil {
		t.Fatalf("%s", status)
	}
	if got := r.me(second); !strings.HasPrefix(got, "401") {
		t.Errorf("the session that the Windows sign-in replaced must be over: %q", got)
	}

	// a cookie that holds nothing the server knows does no harm
	if rec := r.post("/auth/login", login, func(q *http.Request) { q.AddCookie(&http.Cookie{Name: "maillens_session", Value: "not-a-session"}) }); rec.Code != 200 {
		t.Errorf("%d", rec.Code)
	}
}

func TestSameOriginIsAnHTTPOriginOfThisHostAndNothingElse(t *testing.T) {
	cases := []struct {
		name, host, origin, site string
		want                     bool
	}{
		{"no Origin (a request of the browser's own page without one)", "mail.example", "", "", true},
		{"the same host", "mail.example", "https://mail.example", "same-origin", true},
		{"the same host, another port", "mail.example:8443", "https://mail.example", "", true},
		{"the same host in capitals", "Mail.Example", "https://mail.example", "", true},
		{"another host", "mail.example", "https://evil.example", "", false},
		{"a host that only starts the same", "mail.example", "https://mail.example.evil.example", "", false},
		{"the browser says cross-site", "mail.example", "", "cross-site", false},
		{"the browser says cross-site and the Origin is ours", "mail.example", "https://mail.example", "cross-site", false},
		{"Origin null (a sandboxed page)", "mail.example", "null", "", false},
		{"Origin null and no Host (HTTP/1.0)", "", "null", "", false},
		{"an Origin without a host and no Host", "", "https://", "", false},
		{"a host in Origin and none in the request", "", "https://mail.example", "", false},
		{"another scheme", "mail.example", "ftp://mail.example", "", false},
		{"an Origin that is no address", "mail.example", "%zz", "", false},
	}
	for _, c := range cases {
		q := httptest.NewRequest(http.MethodPost, "/maillens/auth/login", nil)
		q.Host = c.host
		if c.origin != "" {
			q.Header.Set("Origin", c.origin)
		}
		if c.site != "" {
			q.Header.Set("Sec-Fetch-Site", c.site)
		}
		if got := sameOrigin(q); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// The routes behind Require only read, but an unsafe method has to pass the same lock as the sign-in routes.
func TestRequireLocksUnsafeMethodsToThisSite(t *testing.T) {
	r := newRig(t, nil)
	c := sessionCookie(r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}))
	change := func(mutate ...func(*http.Request)) int {
		mutate = append([]func(*http.Request){func(q *http.Request) { q.AddCookie(c) }}, mutate...)
		return r.post("/api/change", map[string]string{}, mutate...).Code
	}
	if got := change(); got != http.StatusNoContent {
		t.Fatalf("the page's own request: %d", got)
	}
	if got := change(func(q *http.Request) { q.Header.Set("Origin", "https://mail.example") }); got != http.StatusNoContent {
		t.Errorf("with the Origin of this site: %d", got)
	}
	for name, mutate := range map[string]func(*http.Request){
		"another Origin":     func(q *http.Request) { q.Header.Set("Origin", "https://evil.example") },
		"Origin null":        func(q *http.Request) { q.Header.Set("Origin", "null") },
		"marked cross-site":  func(q *http.Request) { q.Header.Set("Sec-Fetch-Site", "cross-site") },
		"without the header": func(q *http.Request) { q.Header.Del("X-Requested-With") },
	} {
		if got := change(mutate); got != http.StatusForbidden {
			t.Errorf("%s: %d", name, got)
		}
	}
}

func TestSafeNextKeepsToTheBasePathAsTheBrowserReadsIt(t *testing.T) {
	const def = "/maillens/"
	for _, ok := range []string{
		"/maillens/", "/maillens/?q=invoice", "/maillens/help", "/maillens/?q=a%2eb", "/maillens/login?next=x",
	} {
		if got := SafeNext("/maillens", ok); got != ok {
			t.Errorf("%q is fine and came out as %q", ok, got)
		}
	}
	for _, bad := range []string{
		"", "/maillens", "/maillensX/", "/other/", "//evil.example", "/\\evil.example", "\\\\evil", "https://evil.example/",
		"/maillens//evil.example", "/maillens/../other", "/maillens/a\r\nSet-Cookie: x=1",
		// written so that a check of the text alone misses them, and the browser (or the decoding) turns them into the others
		"/maillens/%2e%2e/other", "/maillens/%2E%2E/other", "/maillens/.%2e/other", "/maillens/%2e./other",
		"/maillens/%5c%5cevil.example", "/maillens/%2f%2fevil.example", "/maillens/%0d%0aSet-Cookie:x", "/maillens/%00",
	} {
		if got := SafeNext("/maillens", bad); got != def {
			t.Errorf("%q must not be followed: %q", bad, got)
		}
	}
	// the page at the root of a host has the same rules
	if got := SafeNext("", "/page?q=1"); got != "/page?q=1" {
		t.Errorf("%q", got)
	}
	for _, bad := range []string{"//evil.example", "/%2e%2e/x", "/%2f%2fevil", "https://evil.example"} {
		if got := SafeNext("", bad); got != "/" {
			t.Errorf("%q must not be followed: %q", bad, got)
		}
	}
}

func TestIsHTTPSReadsTheOutermostValueOfTheHeader(t *testing.T) {
	for header, want := range map[string]bool{
		"https": true, "HTTPS": true, " https ": true, "https, http": true, "https,http,http": true,
		"http": false, "": false, "http, https": false, "xhttps": false, "httpss": false, "ftp": false,
	} {
		q := httptest.NewRequest(http.MethodGet, "/", nil)
		if header != "" {
			q.Header.Set("X-Forwarded-Proto", header)
		}
		if got := IsHTTPS(q); got != want {
			t.Errorf("X-Forwarded-Proto %q: %v, want %v", header, got, want)
		}
	}
	direct := httptest.NewRequest(http.MethodGet, "/", nil)
	direct.TLS = &tls.ConnectionState{}
	if !IsHTTPS(direct) {
		t.Error("a TLS connection is HTTPS")
	}
	// the cookie of a browser behind two proxies is Secure
	r := newRig(t, nil)
	rec := r.post("/auth/login", map[string]string{"username": "AB12C34", "password": "s3cret-pw"}, func(q *http.Request) { q.Header.Set("X-Forwarded-Proto", "https, http") })
	if c := sessionCookie(rec); c == nil || !c.Secure {
		t.Errorf("%+v", c)
	}
}

func TestTheLimitOfAnAccountDoesNotCountTheSpacesBeforeTheAt(t *testing.T) {
	for in, want := range map[string]string{
		"ann @example.com": "ann", "Ann@Example.com": "ann", "  AB12C34 ": "ab12c34", "ann  \t@example.com": "ann", "@x": "@x", "Una Person": "una person",
	} {
		if got := accountKey(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestClientIPWritesOneAddressInOneWay(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	at := func(remote string, xff ...string) *http.Request {
		q := httptest.NewRequest(http.MethodGet, "/", nil)
		q.RemoteAddr = remote
		for _, h := range xff {
			q.Header.Add("X-Forwarded-For", h)
		}
		return q
	}
	for name, c := range map[string]struct {
		req     *http.Request
		proxies []netip.Prefix
		want    string
	}{
		"an IPv4 address that arrives as IPv6":    {at("[::ffff:198.51.100.7]:5000"), nil, "198.51.100.7"},
		"the same behind a list of proxies":       {at("[::ffff:198.51.100.7]:5000"), proxies, "198.51.100.7"},
		"an address with a zone":                  {at("[fe80::1%eth0]:5000"), nil, "fe80::1"},
		"a plain address":                         {at("198.51.100.7:5000"), nil, "198.51.100.7"},
		"through a proxy, the nearest hop":        {at("127.0.0.1:5000", "203.0.113.9, 198.51.100.7"), proxies, "198.51.100.7"},
		"through a proxy, a hop written mapped":   {at("127.0.0.1:5000", "::ffff:198.51.100.7"), proxies, "198.51.100.7"},
		"through a proxy that sent no address":    {at("127.0.0.1:5000"), proxies, "127.0.0.1"},
		"a peer that is no address (a pipe)":      {at("pipe"), nil, "pipe"},
		"a forged header from a peer of no proxy": {at("198.51.100.7:5000", "203.0.113.9"), proxies, "198.51.100.7"},
	} {
		if got := clientIP(c.req, c.proxies); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A proxy on this computer that does not pass the address of its client makes every client look like 127.0.0.1. If that
// were taken for a browser on this computer, somebody far away could start a sign-in and have it completed by the person
// who sits at this computer (the sign-on service sees the address of this computer): the forced sign-in the address check
// exists to stop.
func TestSSOAProxyThatHidesItsClientsNeverGetsTheLocalRelaxation(t *testing.T) {
	local := func(s *Settings) {
		s.LocalAddrs = func() []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.0.2.44")}
		}
	}
	hidden := func(q *http.Request) { // nginx on this computer that passes on the protocol but not the address
		q.RemoteAddr = "127.0.0.1:41000"
		q.Header.Set("X-Forwarded-Proto", "https")
	}
	for _, header := range []string{"X-Forwarded-Proto", "X-Forwarded-Host", "X-Real-Ip", "Forwarded", "Via"} {
		r := newRig(t, local)
		mark := func(q *http.Request) {
			q.RemoteAddr = "127.0.0.1:41000"
			q.Header.Set(header, "x")
		}
		token := decode(t, r.post("/auth/sso/start", map[string]string{}, mark))["token"].(string)
		r.now = r.now.Add(2 * time.Second)
		r.sso.set(token, okResult("192.0.2.44")) // the person at this computer opened the link of the stranger
		status, _, rec := r.pollSSO(token, "", mark)
		if status != "mismatch" || sessionCookie(rec) != nil {
			t.Errorf("%s: %s", header, status)
		}
		if !strings.Contains(r.logs.String(), "reason=address_mismatch") || !strings.Contains(r.logs.String(), "never taken for a local one") {
			t.Errorf("%s: the log must say why: %s", header, r.logs.String())
		}
	}
	// the browser on this computer that talks to maillens itself is still let through
	r := newRig(t, local)
	direct := func(q *http.Request) { q.RemoteAddr = "127.0.0.1:50000" }
	token := decode(t, r.post("/auth/sso/start", map[string]string{}, direct))["token"].(string)
	r.now = r.now.Add(2 * time.Second)
	r.sso.set(token, okResult("192.0.2.44"))
	if status, _, _ := r.pollSSO(token, "", direct); status != "ok" {
		t.Errorf("a direct browser on this computer: %s", status)
	}
	_ = hidden
}

// A browser that opens localhost can use ::1 for one request and 127.0.0.1 for the next; both are this computer.
func TestSSOBothLoopbackAddressesAreOneBrowser(t *testing.T) {
	r := newRig(t, func(s *Settings) {
		s.TrustedProxies = nil
		s.LocalAddrs = func() []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1"), netip.MustParseAddr("192.0.2.44")}
		}
	})
	v6 := func(q *http.Request) { q.RemoteAddr = "[::1]:50000" }
	v4 := func(q *http.Request) { q.RemoteAddr = "127.0.0.1:50000" }
	start := func(from func(*http.Request)) string {
		return decode(t, r.post("/auth/sso/start", map[string]string{}, from))["token"].(string)
	}
	token := start(v6)
	r.now = r.now.Add(2 * time.Second)
	r.sso.set(token, okResult("192.0.2.44"))
	if status, _, _ := r.pollSSO(token, "", v4); status != "ok" {
		t.Errorf("started from ::1 and asked from 127.0.0.1: %s", status)
	}
	// but a loopback address is never the same as the address of another computer
	token2 := start(v6)
	r.now = r.now.Add(2 * time.Second)
	r.sso.set(token2, okResult("192.0.2.44"))
	if status, _, _ := r.pollSSO(token2, "198.51.100.7"); status != "mismatch" {
		t.Errorf("another computer: %s", status)
	}
}

// What the sign-on service sends is text from the network and the name of a Windows account can be a person's name or
// an address: the log holds the employee code of the person who signed in and a short mark of anything else.
func TestTheSSOLogHoldsNoWindowsAccountAndNoUntrustedCode(t *testing.T) {
	const person = `CO\Some.Person@example.com`
	r := newRig(t, nil)
	run := func(res SSOResult, browser string) {
		token, _ := r.startSSO(browser, "")
		r.now = r.now.Add(2 * time.Second)
		r.sso.set(token, res)
		r.pollSSO(token, browser)
	}
	run(SSOResult{Status: "ok", ECode: "AB12C34", WindowsUser: person, IP: "198.51.100.7"}, "198.51.100.7")      // signs in
	run(SSOResult{Status: "ok", ECode: "ZZ99Z99", WindowsUser: person, IP: "198.51.100.8"}, "198.51.100.8")      // no account
	run(SSOResult{Status: "ok", ECode: "AB12C34", WindowsUser: person, IP: "192.0.2.99"}, "198.51.100.9")        // another address
	run(SSOResult{Status: "ok", ECode: "Una Person", WindowsUser: person, IP: "198.51.100.10"}, "198.51.100.10") // not a code
	logs := r.logs.String()
	for _, secret := range []string{"Some.Person", "example.com", "windows_user", "ZZ99Z99", "Una Person"} {
		if strings.Contains(logs, secret) {
			t.Errorf("the log holds %q:\n%s", secret, logs)
		}
	}
	for _, want := range []string{"method=sso ee=AB12C34", "reason=no_active_account", "acct=", "reason=address_mismatch"} {
		if !strings.Contains(logs, want) {
			t.Errorf("the log lacks %q:\n%s", want, logs)
		}
	}
}

// fakeDash is the Dash application: it finds a person by employee code, by name and by e-mail address, as the real one
// does, and the code of the profile it answers with is the code of that person.
func fakeDash(t *testing.T) Directory {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		user := strings.ToLower(strings.TrimSpace(body["user"]))
		profile := map[string]string{
			"ab12c34": `{"name":"Test User","ee_code":"AB12C34"}`, "test user": `{"name":"Test User","ee_code":"AB12C34"}`,
			"una person": `{"name":"Una Person","ee_code":"UN02B02"}`, "una@example.com": `{"name":"Una Person","ee_code":"UN02B02"}`,
			"un02b02": `{"name":"Una Person","ee_code":"UN02B02"}`, "no code": `{"name":"No Code","ee_code":""}`,
		}[user]
		switch {
		case body["func"] == "verify_user" && body["password"] == "pw" && profile != "":
			w.WriteHeader(http.StatusOK)
		case body["func"] == "hc_user_processes" && profile != "":
			_, _ = w.Write([]byte(profile))
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	}))
	t.Cleanup(srv.Close)
	return NewDashDirectory(dashapi.New(srv.URL+"/api", "salt", time.Second))
}

// The sign-on service names an employee code. The backend would also find a person by name or by address, which is right
// for somebody who types one, but a name that is another person's code is a different person.
func TestIdentifyTakesAnEmployeeCodeAndNothingElse(t *testing.T) {
	d := fakeDash(t)
	ctx := context.Background()
	for _, code := range []string{"AB12C34", " ab12c34 ", "UN02B02"} {
		id, err := d.Identify(ctx, code)
		if err != nil || !strings.EqualFold(id.EE, strings.TrimSpace(code)) {
			t.Errorf("%q: %+v %v", code, id, err)
		}
	}
	for _, notCode := range []string{"Una Person", "una@example.com", "test user"} {
		if id, err := d.Identify(ctx, notCode); !errors.Is(err, ErrInvalidCredentials) || id.EE != "" {
			t.Errorf("%q is a name or an address, not a code: %+v %v", notCode, id, err)
		}
	}
	if _, err := d.Identify(ctx, "no code"); !errors.Is(err, ErrNoEmployeeCode) {
		t.Errorf("%v", err)
	}
	if _, err := d.Identify(ctx, "nobody"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("%v", err)
	}
	// somebody who types a name and the password is found by it, as before
	if id, err := d.Login(ctx, "Una Person", "pw"); err != nil || id.EE != "UN02B02" {
		t.Errorf("a name typed with the password: %+v %v", id, err)
	}
}

func TestHostOfTakesTheHostAndNothingThatOnlyLooksLikeOne(t *testing.T) {
	for in, want := range map[string]string{
		"localhost": "localhost", "localhost:8765": "localhost", "Mail.Example.COM:8443": "Mail.Example.COM", "mail_1.example": "mail_1.example",
		"127.0.0.1": "127.0.0.1", "127.0.0.1:80": "127.0.0.1", "[::1]:8765": "::1", "[::1]": "::1", "::1": "::1", "[2001:db8::7]:443": "2001:db8::7",
		"localhost:65535": "localhost", "localhost:1": "localhost",
	} {
		if got := HostOf(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{
		"", "localhost:", "localhost:bogus", "localhost:0", "localhost:65536", "localhost:99999", "localhost:-1", "localhost:80@evil",
		"mail.example.com:80@evil", "mail.example.com@evil", "[localhost]", "[[127.0.0.1]]", "[127.0.0.1]", "[::1", "::1]", "[::1%25lo]:80",
		"fe80::1%eth0", "a b", "a\tb", "a/b", "a\\b", "a?b", "a#b", "a%41b", ":8080", "[]:80", "[]",
	} {
		if got := HostOf(bad); got != "" {
			t.Errorf("%q is no host and came out as %q", bad, got)
		}
	}
}
