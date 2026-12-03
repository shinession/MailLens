package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"

	"maillens/internal/access"
	"maillens/internal/accounts"
	"maillens/internal/auth"
	"maillens/internal/model"
	"maillens/internal/source"
)

// opener is the Outlook of these tests: it records what it was asked to open and answers with err.
type opener struct {
	mu    sync.Mutex
	calls [][2]string
	err   error
}

func (o *opener) open(_ context.Context, storeKey, entryID string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, [2]string{storeKey, entryID})
	return o.err
}

func (o *opener) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return len(o.calls)
}

// thisComputer is an address of the computer that runs the program in these tests.
const thisComputer = "192.0.2.44"

// outlookEnv is the page with a sign-in behind a reverse proxy on this computer (127.0.0.1) that passes on the address of
// the browser, the way nginx does in front of this program.
func outlookEnv(t *testing.T, r *fakeReader, o *opener) *env {
	t.Helper()
	users := &fakeUsers{m: map[string]accounts.Account{
		eeOwner: {EE: eeOwner, Name: "Olive Owner", Email: "owner@example.com", Activated: true},
		eeUna:   {EE: eeUna, Name: "Una Person", Email: "una@example.com", Activated: true},
	}}
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc := auth.NewService(auth.Settings{
		BasePath: base, Log: log, Directory: fakeDirectory{}, PasswordLogin: true,
		Authorizer:     &access.Resolver{Users: users, OwnerEmail: "owner@example.com"},
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")},
		LocalAddrs: func() []netip.Addr {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr(thisComputer)}
		},
	})
	opt := Options{Reader: r, Log: log, PageSize: 25, Version: "9.9.9", BasePath: base, Auth: svc}
	if o != nil {
		opt.OpenMessage = o.open
	}
	s, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, h: s.Handler(), svc: svc, users: users, reader: r, log: logs}
}

// from sends a request as a browser at the address `client` would, through the proxy on this computer. The script of the
// page adds the header of its own requests; hdr can take it away or add to it.
func (e *env) from(method, target, sid, client string, hdr ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = "mail.example.com"
	req.RemoteAddr = "127.0.0.1:45000"
	req.Header.Set("X-Forwarded-For", client)
	req.Header.Set("X-Requested-With", auth.RequestedWith)
	req.AddCookie(&http.Cookie{Name: "maillens_session", Value: sid})
	for i := 0; i+1 < len(hdr); i += 2 {
		if hdr[i+1] == "" {
			req.Header.Del(hdr[i])
		} else {
			req.Header.Set(hdr[i], hdr[i+1])
		}
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func mailInOutlook() *fakeReader {
	m := msg9()
	m.StoreKey = "mailbox:owner"
	m.EntryID = "ENTRY-9"
	gone := msg9()
	gone.ID, gone.EntryID = 12, ""
	una := msg9()
	una.ID, una.SenderEmail, una.StoreKey, una.EntryID = 13, "una@example.com", "pst:archive", "ENTRY-13"
	return &fakeReader{msgs: map[int64]model.Message{9: m, 12: gone, 13: una}}
}

func TestTheOwnerOpensAMessageInOutlookFromThisComputer(t *testing.T) {
	o := &opener{}
	e := outlookEnv(t, mailInOutlook(), o)
	sid := e.session(eeOwner)

	for _, client := range []string{thisComputer, "127.0.0.1"} {
		rec := e.from("POST", base+"/api/message/9/open", sid, client)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
			t.Fatalf("from %s: %d %s", client, rec.Code, rec.Body)
		}
	}
	if o.count() != 2 || o.calls[0] != [2]string{"mailbox:owner", "ENTRY-9"} {
		t.Errorf("Outlook is asked for the item that holds the message: %v", o.calls)
	}

	// the page is told that the button is for this person, on this computer
	var m messageDTO
	decode(t, e.from("GET", base+"/api/message/9", sid, thisComputer), &m)
	if !m.OpenOutlook {
		t.Errorf("the owner on this computer gets the button: %+v", m)
	}
	m = messageDTO{}
	decode(t, e.from("GET", base+"/api/message/9", sid, "198.51.100.7"), &m)
	if m.OpenOutlook {
		t.Errorf("the owner at another computer does not: %+v", m)
	}
	if body := e.from("GET", base+"/api/message/9", sid, thisComputer).Body.String(); strings.Contains(body, "ENTRY-9") || strings.Contains(body, "mailbox:owner") {
		t.Errorf("nobody is told how Outlook knows the message: %s", body)
	}
	// the log says why the button is missing, once for every address
	e.from("GET", base+"/api/message/9", sid, "198.51.100.7")
	e.from("GET", base+"/api/message/9", sid, "198.51.100.8")
	log := e.log.String()
	if strings.Count(log, "Open in Outlook is not offered") != 2 || !strings.Contains(log, "client=198.51.100.7") || !strings.Contains(log, "client=198.51.100.8") ||
		strings.Contains(log, "client=192.0.2.44") || strings.Contains(log, "ENTRY-9") {
		t.Errorf("the log of the owners that are not on this computer:\n%s", log)
	}
}

func TestOnlyTheOwnerOnThisComputerMayOpenAMessageInOutlook(t *testing.T) {
	o := &opener{}
	e := outlookEnv(t, mailInOutlook(), o)
	owner, una := e.session(eeOwner), e.session(eeUna)

	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		code int
	}{
		"nobody signed in":                         {e.from("POST", base+"/api/message/9/open", "", thisComputer), 401},
		"somebody else, on this computer":          {e.from("POST", base+"/api/message/13/open", una, thisComputer), 403},
		"the owner at another computer":            {e.from("POST", base+"/api/message/9/open", owner, "198.51.100.7"), 403},
		"the owner without the header of the page": {e.from("POST", base+"/api/message/9/open", owner, thisComputer, "X-Requested-With", ""), 403},
		"the owner from another site":              {e.from("POST", base+"/api/message/9/open", owner, thisComputer, "Origin", "http://evil.example"), 403},
		"a link of another site":                   {e.from("POST", base+"/api/message/9/open", owner, thisComputer, "Sec-Fetch-Site", "cross-site"), 403},
		"a message that does not exist":            {e.from("POST", base+"/api/message/99/open", owner, thisComputer), 404},
		"a bad number":                             {e.from("POST", base+"/api/message/x/open", owner, thisComputer), 400},
		"a message without an item":                {e.from("POST", base+"/api/message/12/open", owner, thisComputer), 404},
	} {
		if c.rec.Code != c.code {
			t.Errorf("%s: %d, want %d: %s", name, c.rec.Code, c.code, c.rec.Body)
		}
	}
	if o.count() != 0 {
		t.Errorf("Outlook was asked to open something: %v", o.calls)
	}
	// reading is not opening: a GET of the address does nothing
	if rec := e.from("GET", base+"/api/message/9/open", owner, thisComputer); rec.Code != 405 && rec.Code != 404 {
		t.Errorf("GET: %d", rec.Code)
	}
	if o.count() != 0 {
		t.Errorf("a GET opened a message: %v", o.calls)
	}
	// the person who is not the owner is never told that there is a button
	var m messageDTO
	decode(t, e.from("GET", base+"/api/message/13", una, thisComputer), &m)
	if m.OpenOutlook {
		t.Errorf("%+v", m)
	}
}

func TestWhatGoesWrongWithOutlookIsToldInWords(t *testing.T) {
	for name, c := range map[string]struct {
		err  error
		code int
		text string
	}{
		"the message was deleted":   {fmt.Errorf("%w: x", source.ErrGone), 404, "not in Outlook any more"},
		"the data file is not open": {fmt.Errorf("%w: x", source.ErrNoStore), 404, "not open in Outlook"},
		"Outlook is not running":    {fmt.Errorf("%w: connect", ErrOutlookUnavailable), 503, "not running"},
		"Outlook is too slow":       {context.DeadlineExceeded, 504, "did not answer"},
		"Outlook refuses":           {errors.New("display the item: HRESULT 0x80004005"), 502, "0x80004005"},
	} {
		o := &opener{err: c.err}
		e := outlookEnv(t, mailInOutlook(), o)
		rec := e.from("POST", base+"/api/message/9/open", e.session(eeOwner), thisComputer)
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.text) {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestThePageWithoutOutlookOffersNothingToOpen(t *testing.T) {
	e := outlookEnv(t, mailInOutlook(), nil) // no opener: this build or this system has no Outlook to ask
	sid := e.session(eeOwner)
	if rec := e.from("POST", base+"/api/message/9/open", sid, thisComputer); rec.Code != 404 {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	var m messageDTO
	decode(t, e.from("GET", base+"/api/message/9", sid, thisComputer), &m)
	if m.OpenOutlook {
		t.Errorf("%+v", m)
	}
}

// Without a sign-in nobody is asked who they are, so a page of another site could make the browser of the owner send the
// request unless the page checks that it comes from its own script.
func TestWithoutASignInOnlyTheScriptOfThePageOpensAMessage(t *testing.T) {
	o := &opener{}
	h := newLocal(t, mailInOutlook(), func(opt *Options) { opt.OpenMessage = o.open })
	post := func(hdr ...string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/message/9/open", nil)
		req.Host = local
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := post("X-Requested-With", auth.RequestedWith); code != 200 || o.count() != 1 {
		t.Fatalf("the script of the page: %d, opened %d", code, o.count())
	}
	for name, hdr := range map[string][]string{
		"a form of another site":                         {},
		"a script of another site":                       {"X-Requested-With", auth.RequestedWith, "Origin", "http://evil.example"},
		"a request that the browser marks as cross-site": {"X-Requested-With", auth.RequestedWith, "Sec-Fetch-Site", "cross-site"},
	} {
		if code := post(hdr...); code != 403 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if o.count() != 1 {
		t.Errorf("only the first request opened a message: %v", o.calls)
	}
}
