package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/access"
	"maillens/internal/accounts"
	"maillens/internal/auth"
	"maillens/internal/model"
)

// The people of these tests are invented. The owner of the mailbox is the account whose address is owner@example.com.
const (
	eeOwner = "OW01A01"
	eeUna   = "UN02B02"
	eeNoMel = "NM03C03" // an account without an e-mail address
	eeGone  = "GN04D04" // an account that is not active
	base    = "/maillens"
)

// fakeUsers is the table of accounts.
type fakeUsers struct {
	mu  sync.Mutex
	m   map[string]accounts.Account
	err error
}

func (f *fakeUsers) Lookup(_ context.Context, ee string) (accounts.Account, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return accounts.Account{}, false, f.err
	}
	a, ok := f.m[ee]
	return a, ok, nil
}

func (f *fakeUsers) set(ee string, fn func(*accounts.Account)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := f.m[ee]
	fn(&a)
	f.m[ee] = a
}

// fakeDirectory lets the login page offer a password; nobody signs in through it in these tests.
type fakeDirectory struct{}

func (fakeDirectory) Login(context.Context, string, string) (auth.Identity, error) {
	return auth.Identity{}, auth.ErrInvalidCredentials
}
func (fakeDirectory) Identify(context.Context, string) (auth.Identity, error) {
	return auth.Identity{}, auth.ErrInvalidCredentials
}

// env is the page with a sign-in, behind a reverse proxy at /maillens.
type env struct {
	t      *testing.T
	h      http.Handler
	svc    *auth.Service
	users  *fakeUsers
	reader *fakeReader
	log    *bytes.Buffer
}

func newEnv(t *testing.T, r *fakeReader, opts ...func(*Options)) *env {
	t.Helper()
	users := &fakeUsers{m: map[string]accounts.Account{
		eeOwner: {EE: eeOwner, Name: "Olive Owner", Email: " Owner@Example.com ", Activated: true},
		eeUna:   {EE: eeUna, Name: "Una Person", Email: "Una@Example.com", Activated: true},
		eeNoMel: {EE: eeNoMel, Name: "Nina NoMail", Email: "", Activated: true},
		eeGone:  {EE: eeGone, Name: "Greg Gone", Email: "greg@example.com", Activated: false},
	}}
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	svc := auth.NewService(auth.Settings{
		BasePath: base, Log: log, Directory: fakeDirectory{}, PasswordLogin: true,
		Authorizer: &access.Resolver{Users: users, OwnerEmail: "owner@example.com"},
	})
	opt := Options{Reader: r, Log: log, PageSize: 25, Version: "9.9.9", BasePath: base, Auth: svc, PhotoURLTemplate: "/api/static/hr/{ee_code}.webp"}
	for _, f := range opts {
		f(&opt)
	}
	s, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, h: s.Handler(), svc: svc, users: users, reader: r, log: logs}
}

// session signs somebody in without going through the login page and returns the value of their cookie.
func (e *env) session(ee string) string {
	e.t.Helper()
	u, _, _ := e.users.Lookup(context.Background(), ee)
	sid, err := e.svc.IssueSession(context.Background(), auth.User{EE: ee, Name: u.Name})
	if err != nil {
		e.t.Fatal(err)
	}
	return sid
}

// do sends a request with the cookie of a session ("" for nobody) and the headers of a browser behind the proxy.
func (e *env) do(method, target, sid string, hdr ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = "mail.example.com"
	if sid != "" {
		req.AddCookie(&http.Cookie{Name: "maillens_session", Value: sid})
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec
}

func (e *env) get(target, sid string, hdr ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodGet, target, sid, hdr...)
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("%d %q: %v", rec.Code, rec.Body, err)
	}
}

func jsonKeys(t *testing.T, rec *httptest.ResponseRecorder) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	decode(t, rec, &m)
	return m
}

// inbox is the mail of the tests: one message for Una (as To, with Cleo in Bcc), one for Cleo only.
func inbox() *fakeReader {
	forUna := msg9()
	forUna.Recipients = []model.Recipient{
		{Kind: model.RcptTo, Name: "Una", Address: "una@example.com"},
		{Kind: model.RcptBcc, Name: "Cleo", Address: "cleo@example.com"},
	}
	forUna.BccNames, forUna.BccAddrs = "Cleo", []string{"cleo@example.com"}
	bccUna := msg9()
	bccUna.ID = 11
	bccUna.Recipients = []model.Recipient{
		{Kind: model.RcptTo, Name: "Ben", Address: "ben@example.com"},
		{Kind: model.RcptBcc, Name: "Una", Address: "UNA@example.com"},
		{Kind: model.RcptBcc, Name: "Dan", Address: "dan@example.com"},
	}
	bccUna.BccNames, bccUna.BccAddrs = "Una; Dan", []string{"una@example.com", "dan@example.com"}
	secret := msg9()
	secret.ID, secret.SenderEmail = 10, "ceo@example.com"
	secret.Recipients = []model.Recipient{{Kind: model.RcptTo, Name: "Cleo", Address: "cleo@example.com"}}
	secret.BccNames, secret.BccAddrs = "", nil
	secret.Subject, secret.Body = "Not for Una", "private text"
	return &fakeReader{
		msgs:    map[int64]model.Message{9: forUna, 10: secret, 11: bccUna},
		status:  model.Status{Messages: 40, DBSizeBytes: 1 << 20, Mailbox: "mailbox:owner", ServerVersion: "18.1"},
		folders: []model.FolderCount{{Path: `box\Inbox`, Count: 40}},
		countFor: map[string]int64{
			scopeKey(model.MailOf("una@example.com")):  3,
			scopeKey(model.MailOf("cleo@example.com")): 12,
		},
		foldersFor: map[string][]model.FolderCount{
			scopeKey(model.MailOf("una@example.com")):  {{Path: `box\Inbox\Una`, Count: 3}},
			scopeKey(model.MailOf("cleo@example.com")): {{Path: `box\Inbox\Cleo`, Count: 12}},
		},
	}
}

func TestVisitorsWithoutASessionGetTheLoginPageAndNothingElse(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)

	for _, target := range []string{base + "/", base + "/help", base + "/attachment/9/1"} {
		rec := e.get(target, "")
		loc := rec.Header().Get("Location")
		if rec.Code != http.StatusSeeOther || !strings.HasPrefix(loc, base+"/login?next=") {
			t.Errorf("%s: %d %q: a page sends a visitor to the login page", target, rec.Code, loc)
		}
		if next, _ := url.QueryUnescape(strings.TrimPrefix(loc, base+"/login?next=")); next != target {
			t.Errorf("%s: the login page brings the visitor back to %q", target, next)
		}
	}
	for _, target := range []string{base + "/api/search?q=invoice", base + "/api/message/9", base + "/api/message/9/html", base + "/api/status", base + "/api/folders"} {
		rec := e.get(target, "")
		var body map[string]string
		decode(t, rec, &body)
		if rec.Code != http.StatusUnauthorized || body["code"] != "login_required" || body["error"] == "" {
			t.Errorf("%s: %d %s", target, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "Hello") || strings.Contains(rec.Body.String(), "jane@example.com") {
			t.Errorf("%s: a visitor learns nothing of the mail", target)
		}
	}
	if r.asked() != 0 {
		t.Errorf("the database is not asked for a visitor: %d calls", r.asked())
	}

	// what is open: the login page and what it needs to be drawn, and the language switch
	if rec := e.get(base+"/login", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `id="login-form"`) {
		t.Errorf("login: %d", rec.Code)
	}
	for _, f := range []string{"shell.css", "shell.js", "login.js", "theme-init.js", "logo.svg", "logo-dark.svg", "icons.svg", "favicon.svg"} {
		if rec := e.get(base+"/static/"+f, ""); rec.Code != 200 {
			t.Errorf("static %s: %d", f, rec.Code)
		}
	}
	if rec := e.get(base+"/lang?set=zh&next="+url.QueryEscape(base+"/login"), ""); rec.Code != http.StatusSeeOther {
		t.Errorf("lang: %d", rec.Code)
	}
	// what is not below the base path does not exist
	for _, target := range []string{"/", "/login", "/api/search", "/static/shell.css", "/attachment/9/1"} {
		if rec := e.get(target, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s is not served below another address: %d", target, rec.Code)
		}
	}
	if rec := e.get(base, ""); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != base+"/" {
		t.Errorf("the address without the slash: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}

func TestAnUnknownOrForgedSessionIsNoSession(t *testing.T) {
	e := newEnv(t, inbox())
	for _, sid := range []string{"nonsense", strings.Repeat("a", 64), "' OR 1=1 --"} {
		if rec := e.get(base+"/api/status", sid); rec.Code != http.StatusUnauthorized {
			t.Errorf("session %q: %d", sid, rec.Code)
		}
		if rec := e.get(base+"/", sid); rec.Code != http.StatusSeeOther {
			t.Errorf("session %q: %d", sid, rec.Code)
		}
	}
}

func TestTheOwnerOfTheMailboxSeesEverything(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	sid := e.session(eeOwner)

	if rec := e.get(base+"/api/search?q=hello", sid); rec.Code != 200 {
		t.Fatalf("search: %d %s", rec.Code, rec.Body)
	}
	if sc := r.searchCalls[0].Scope; !sc.All {
		t.Errorf("the owner searches all mail: %+v", sc)
	}

	var m messageDTO
	rec := e.get(base+"/api/message/10", sid)
	decode(t, rec, &m)
	if rec.Code != 200 || m.Subject != "Not for Una" {
		t.Errorf("the owner reads every message: %d %+v", rec.Code, m)
	}
	m = messageDTO{}
	decode(t, e.get(base+"/api/message/9", sid), &m)
	if m.Bcc != "Cleo" {
		t.Errorf("the owner sees the Bcc list: %q", m.Bcc)
	}

	var st statusDTO
	decode(t, e.get(base+"/api/status", sid), &st)
	if !st.Admin || st.Messages != 40 || st.Mailbox != "mailbox:owner" || st.DBSizeBytes != 1<<20 || st.Attachments == nil {
		t.Errorf("the owner sees the state of the index: %+v", st)
	}
	var fs []folderDTO
	decode(t, e.get(base+"/api/folders", sid), &fs)
	if len(fs) != 1 || fs[0].Count != 40 || !r.foldScopes[0].All {
		t.Errorf("folders: %+v %+v", fs, r.foldScopes)
	}
	for _, sc := range append(append(append([]model.Scope{}, r.msgScopes...), r.attScopes...), r.foldScopes...) {
		if !sc.All {
			t.Errorf("every question of the owner is about all mail: %+v", sc)
		}
	}
}

func TestSomebodyElseSeesOnlyTheMailTheyArePartOf(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	sid := e.session(eeUna)
	want := model.MailOf("una@example.com")

	e.get(base+"/api/search?q=hello&page=2", sid)
	e.get(base+"/api/folders", sid)
	e.get(base+"/api/message/9", sid)
	e.get(base+"/api/status", sid)
	check := func(what string, got model.Scope) {
		t.Helper()
		if got.All || len(got.Addrs) != 1 || got.Addrs[0] != "una@example.com" {
			t.Errorf("%s: the scope is %+v, want the address of the account in lower case: %+v", what, got, want)
		}
	}
	check("search", r.searchCalls[0].Scope)
	check("folders", r.foldScopes[0])
	check("message", r.msgScopes[0])
	check("count", r.countScopes[0])

	var fs []folderDTO
	decode(t, e.get(base+"/api/folders", sid), &fs)
	if len(fs) != 1 || fs[0].Path != `box\Inbox\Una` || fs[0].Count != 3 {
		t.Errorf("the folders and their counts are those of the mail the person may see: %+v", fs)
	}

	// the state of the index says nothing but how much they can see
	rec := e.get(base+"/api/status", sid)
	keys := jsonKeys(t, rec)
	if len(keys) != 2 || string(keys["admin"]) != "false" || string(keys["visible"]) != "3" {
		t.Errorf("the status of a person: %s", rec.Body)
	}
	for _, leak := range []string{"mailbox", "owner", "40", "db_size", "attachments", "sync", "last_run"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the status of a person mentions %q: %s", leak, rec.Body)
		}
	}
}

func TestWhatThePersonSeesOfAMessage(t *testing.T) {
	r := inbox()
	broken := r.msgs[9]
	broken.FetchError = `cannot open the item: "ENTRY" (HRESULT 0x80004005)`
	r.msgs[9] = broken
	e := newEnv(t, r)
	sid := e.session(eeUna)

	var m messageDTO
	rec := e.get(base+"/api/message/9", sid)
	decode(t, rec, &m)
	if rec.Code != 200 || m.Subject != "Hello" || m.Body != "Hi there" {
		t.Fatalf("a message they are part of: %d %s", rec.Code, rec.Body)
	}
	if m.OpenOutlook || strings.Contains(rec.Body.String(), "ENTRY") || strings.Contains(rec.Body.String(), "open_outlook") {
		t.Errorf("only the owner can open a message in Outlook, and nobody is told how Outlook knows it: %s", rec.Body)
	}
	if m.Bcc != "" || strings.Contains(rec.Body.String(), "Cleo") || strings.Contains(rec.Body.String(), "cleo@") {
		t.Errorf("somebody who is not in the Bcc list does not see it: %s", rec.Body)
	}
	if !m.FetchFailed || m.FetchError != "" || strings.Contains(rec.Body.String(), "HRESULT") {
		t.Errorf("they learn that the text is missing, not why: %+v", m)
	}

	// a person in the Bcc list sees that they were, and nobody else
	m = messageDTO{}
	rec = e.get(base+"/api/message/11", sid)
	decode(t, rec, &m)
	if rec.Code != 200 || m.Bcc != "Una@Example.com" {
		t.Errorf("they see their own address in the Bcc list: %q", m.Bcc)
	}
	if strings.Contains(rec.Body.String(), "Dan") || strings.Contains(rec.Body.String(), "dan@") {
		t.Errorf("and not who else was in it: %s", rec.Body)
	}
}

func TestAMessageThatIsNotTheirsDoesNotExistForThem(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	sid := e.session(eeUna)

	other := e.get(base+"/api/message/10", sid) // exists, but is about somebody else
	none := e.get(base+"/api/message/99999", sid)
	if other.Code != http.StatusNotFound || other.Code != none.Code || other.Body.String() != none.Body.String() {
		t.Errorf("a message that is not theirs and one that is not there answer alike:\n%d %s\n%d %s", other.Code, other.Body, none.Code, none.Body)
	}
	if strings.Contains(other.Body.String(), "Not for Una") || strings.Contains(other.Body.String(), "private text") {
		t.Errorf("nothing of it leaks: %s", other.Body)
	}
}

func TestAttachmentsFollowTheSameRule(t *testing.T) {
	dir, uid := attachmentFolder(t, "%PDF secret")
	r := inbox()
	r.atts = map[int64][]model.AttachmentRef{
		9:  {{Position: 1, FileName: "mine.pdf", Size: 11, UID: uid, State: model.AttSaved}},
		10: {{Position: 1, FileName: "theirs.pdf", Size: 11, UID: uid, State: model.AttSaved}},
	}
	e := newEnv(t, r, withFiles(dir))
	una, owner := e.session(eeUna), e.session(eeOwner)

	if rec := e.get(base+"/attachment/9/1", una); rec.Code != 200 || rec.Body.String() != "%PDF secret" {
		t.Errorf("an attachment of a message they are part of: %d", rec.Code)
	}
	other := e.get(base+"/attachment/10/1", una)
	none := e.get(base+"/attachment/12345/1", una)
	if other.Code != http.StatusNotFound || other.Code != none.Code || other.Body.String() != none.Body.String() || strings.Contains(other.Body.String(), "%PDF") {
		t.Errorf("the file of somebody else's message is not theirs: %d %s / %d %s", other.Code, other.Body, none.Code, none.Body)
	}
	if rec := e.get(base+"/attachment/10/1", owner); rec.Code != 200 {
		t.Errorf("the owner gets every file: %d", rec.Code)
	}
	var m messageDTO
	decode(t, e.get(base+"/api/message/9", una), &m)
	if len(m.AttachmentFiles) != 1 || m.AttachmentFiles[0].URL != base+"/attachment/9/1" {
		t.Errorf("%+v", m.AttachmentFiles)
	}
}

func TestSomebodyWithoutAnAddressSeesNothing(t *testing.T) {
	// the attachment folder is open, so that the request gets as far as the rule about who may have the file
	dir, uid := attachmentFolder(t, "%PDF secret")
	r := inbox()
	r.atts = map[int64][]model.AttachmentRef{9: {{Position: 1, FileName: "mine.pdf", Size: 11, UID: uid, State: model.AttSaved}}}
	e := newEnv(t, r, withFiles(dir))
	sid := e.session(eeNoMel)

	rec := e.get(base+"/api/search?q=hello", sid)
	var out searchResponse
	decode(t, rec, &out)
	if rec.Code != 200 || out.Hits == nil || len(out.Hits) != 0 {
		t.Errorf("search: %d %s", rec.Code, rec.Body)
	}
	if rec := e.get(base+"/api/message/9", sid); rec.Code != http.StatusNotFound {
		t.Errorf("message: %d", rec.Code)
	}
	if rec := e.get(base+"/api/message/9/html", sid); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "Hello") {
		t.Errorf("the document of a message: %d %s", rec.Code, rec.Body)
	}
	if rec := e.get(base+"/api/folders", sid); rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("folders: %d %s", rec.Code, rec.Body)
	}
	var st personStatusDTO
	decode(t, e.get(base+"/api/status", sid), &st)
	if st.Admin || st.Visible != 0 {
		t.Errorf("status: %+v", st)
	}
	if rec := e.get(base+"/attachment/9/1", sid); rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "%PDF") {
		t.Errorf("attachment: %d %s", rec.Code, rec.Body)
	}
	if r.asked() != 0 {
		t.Errorf("the database is not asked for somebody who has no address: %d calls", r.asked())
	}
	page := e.get(base+"/", sid).Body.String()
	if !strings.Contains(page, "has no e-mail address") {
		t.Error("the page says why there is nothing to show")
	}
}

// A placeholder in the account table ("-", "n/a") is no address: the person sees nothing, and the page says why.
func TestAPlaceholderInsteadOfAnAddressSeesNothingToo(t *testing.T) {
	for _, placeholder := range []string{"-", "n/a", "una@example.com,ben@example.com"} {
		r := inbox()
		e := newEnv(t, r)
		e.users.set(eeNoMel, func(a *accounts.Account) { a.Email = placeholder })
		sid := e.session(eeNoMel)
		var out searchResponse
		rec := e.get(base+"/api/search?q=hello", sid)
		decode(t, rec, &out)
		if rec.Code != 200 || out.Hits == nil || len(out.Hits) != 0 {
			t.Errorf("%q: search %d %s", placeholder, rec.Code, rec.Body)
		}
		if rec := e.get(base+"/api/message/9", sid); rec.Code != http.StatusNotFound {
			t.Errorf("%q: message %d", placeholder, rec.Code)
		}
		if rec := e.get(base+"/api/message/9/html", sid); rec.Code != http.StatusNotFound {
			t.Errorf("%q: the document of a message %d", placeholder, rec.Code)
		}
		if r.asked() != 0 {
			t.Errorf("%q: the database is not asked for somebody who has no address: %d calls", placeholder, r.asked())
		}
		if page := e.get(base+"/", sid).Body.String(); !strings.Contains(page, "has no e-mail address") {
			t.Errorf("%q: the page says why there is nothing to show", placeholder)
		}
	}
}

// Two different scopes never share a key of the caches, whatever an address holds, and one scope has one key.
func TestScopeKeysNeverCollide(t *testing.T) {
	// what the first key (the addresses joined with a comma) made one: a scope of two people and a scope of one entry
	// that holds a comma
	two := model.MailOf("a@example.com", "b@example.com")
	oneWithAComma := model.Scope{Addrs: []string{"a@example.com,b@example.com"}}
	if scopeKey(two) == scopeKey(oneWithAComma) {
		t.Error("a scope of two people and one that holds a comma share a key: one would be served the other's counts and folders")
	}
	keys := map[string]string{}
	for name, sc := range map[string]model.Scope{
		"the owner": model.AllMail(), "nobody": {}, "a": model.MailOf("a@example.com"), "b": model.MailOf("b@example.com"),
		"a and b": two, "ab": model.MailOf("ab@example.com"),
	} {
		k := scopeKey(sc)
		if other, dup := keys[k]; dup {
			t.Errorf("%s and %s share the key %q", name, other, k)
		}
		keys[k] = name
	}
	if scopeKey(two) != scopeKey(model.MailOf("b@example.com", "a@example.com")) {
		t.Error("the order of the addresses does not make another scope")
	}
	if scopeKey(model.MailOf("A@Example.com ")) != scopeKey(model.MailOf("a@example.com")) {
		t.Error("the spelling does not make another scope")
	}
	if scopeKey(model.Scope{Addrs: []string{"a@example.com", "b@example.com;"}}) != scopeKey(model.MailOf("a@example.com")) {
		t.Error("what cannot match is not part of the scope")
	}
	// a person a whole mailbox is shared with sees all of it: never the key of the same person without it, nor the owner's
	reader := model.Scope{Addrs: []string{"a@example.com"}, Shared: model.ShareKeysOf("a@example.com"), Whole: true}
	plain := reader
	plain.Whole = false
	if k := scopeKey(reader); k == scopeKey(plain) || k == scopeKey(model.AllMail()) {
		t.Errorf("a reader of the whole mailbox shares the key %q", k)
	}
	inRegister := func(sc model.Scope) model.Scope { return model.Scope{Mailboxes: map[int]model.Scope{1: sc}} }
	if scopeKey(inRegister(reader)) == scopeKey(inRegister(plain)) {
		t.Error("in a register a reader of the whole mailbox shares the key of the same person without it")
	}
}

// The state of the whole index is asked for the scope of the owner, and only the owner's page asks.
func TestTheStateOfTheIndexIsAskedForTheOwnerOnly(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	if rec := e.get(base+"/api/status", e.session(eeUna)); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	r.mu.Lock()
	calls := r.statusCalls
	r.mu.Unlock()
	if calls != 0 {
		t.Errorf("a person's page must not ask for the state of the index: %d calls", calls)
	}
	if rec := e.get(base+"/api/status", e.session(eeOwner)); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	r.mu.Lock()
	scopes := append([]model.Scope(nil), r.statusScopes...)
	r.mu.Unlock()
	if len(scopes) != 1 || !scopes[0].All {
		t.Errorf("the owner's page asks with the scope of all mail: %+v", scopes)
	}
	// the fake refuses like the database does
	if _, err := r.Status(context.Background(), model.MailOf("una@example.com")); err == nil {
		t.Error("the state of the index for a person must be refused")
	}
}

// The language is the person's own choice, made on this page: a link or an image on another site must not make it.
func TestTheLanguageIsOnlyChangedFromThePageItself(t *testing.T) {
	e := newEnv(t, inbox())
	langCookie := func(rec *httptest.ResponseRecorder) *http.Cookie {
		for _, c := range rec.Result().Cookies() {
			if c.Name == "maillens_lang" {
				return c
			}
		}
		return nil
	}
	target := base + "/lang?set=zh&next=" + url.QueryEscape(base+"/help")
	rec := e.get(target, "", "Sec-Fetch-Site", "cross-site")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base+"/help" || langCookie(rec) != nil {
		t.Errorf("from another site: %d %q %+v (the person is sent on, and nothing is set)", rec.Code, rec.Header().Get("Location"), langCookie(rec))
	}
	for _, site := range []string{"", "same-origin", "same-site", "none"} { // the page itself, a bookmark, the address bar
		hdr := []string{}
		if site != "" {
			hdr = []string{"Sec-Fetch-Site", site}
		}
		if c := langCookie(e.get(target, "", hdr...)); c == nil || c.Value != "zh" {
			t.Errorf("Sec-Fetch-Site %q: %+v", site, c)
		}
	}
	// behind two proxies the cookie is still Secure
	if c := langCookie(e.get(target, "", "X-Forwarded-Proto", "https, http")); c == nil || !c.Secure {
		t.Errorf("%+v", c)
	}
}

func TestADeactivatedAccountLosesAccessAtOnce(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	sid := e.session(eeUna)
	if rec := e.get(base+"/api/status", sid); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	e.users.set(eeUna, func(a *accounts.Account) { a.Activated = false })

	rec := e.get(base+"/api/search?q=hello", sid)
	var body map[string]string
	decode(t, rec, &body)
	if rec.Code != http.StatusUnauthorized || body["code"] != "no_access" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if len(r.searchCalls) != 0 {
		t.Error("the search did not run")
	}
	cleared := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "maillens_session" && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("the cookie is cleared")
	}
	// the session is gone for good, even if the account is switched on again
	e.users.set(eeUna, func(a *accounts.Account) { a.Activated = true })
	if rec := e.get(base+"/api/status", sid); rec.Code != http.StatusUnauthorized {
		t.Errorf("the session ended with the deactivation: %d", rec.Code)
	}

	// a page sends them to the login page with the reason
	sid = e.session(eeGone)
	rec = e.get(base+"/", sid)
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || !strings.Contains(loc, "error=no_access") {
		t.Errorf("%d %q", rec.Code, loc)
	}
	if page := e.get(base+"/login?error=no_access", "").Body.String(); !strings.Contains(page, "not active") {
		t.Error("the login page says that the account is not active")
	}
}

func TestAChangedAddressCountsAtOnce(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	sid := e.session(eeUna)
	e.get(base+"/api/search?q=x", sid)
	e.users.set(eeUna, func(a *accounts.Account) { a.Email = "una.new@example.com" })
	e.get(base+"/api/search?q=x", sid)
	got := r.searchCalls[len(r.searchCalls)-1].Scope
	if got.All || len(got.Addrs) != 1 || got.Addrs[0] != "una.new@example.com" {
		t.Errorf("the next question is about the new address: %+v", got)
	}
	// and an account that becomes the owner's address becomes the owner
	e.users.set(eeUna, func(a *accounts.Account) { a.Email = "OWNER@example.com" })
	e.get(base+"/api/search?q=x", sid)
	if !r.searchCalls[len(r.searchCalls)-1].Scope.All {
		t.Error("the owner is the account with the address of the mailbox")
	}
}

func TestWhenTheAccountsCannotBeReadNothingIsShown(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	sid := e.session(eeOwner)
	e.users.mu.Lock()
	e.users.err = errors.New("connection refused")
	e.users.mu.Unlock()

	rec := e.get(base+"/api/message/9", sid)
	var body map[string]string
	decode(t, rec, &body)
	if rec.Code != http.StatusServiceUnavailable || body["code"] != "unavailable" || strings.Contains(rec.Body.String(), "refused") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if rec := e.get(base+"/api/message/9/html", sid); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "refused") {
		t.Errorf("the document of a message: %d %s", rec.Code, rec.Body)
	}
	if rec := e.get(base+"/", sid); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("a page: %d", rec.Code)
	}
	if r.asked() != 0 {
		t.Errorf("without an answer there is no access, not even for the owner: %d calls", r.asked())
	}
}

func TestOnlyReadingIsAllowedWithASessionToo(t *testing.T) {
	e := newEnv(t, inbox())
	sid := e.session(eeOwner)
	for _, target := range []string{base + "/api/search", base + "/api/status", base + "/api/folders", base + "/api/message/9", base + "/api/message/9/html", base + "/attachment/9/1", base + "/", base + "/help"} {
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
			rec := e.do(method, target, sid, "X-Requested-With", "maillens")
			if rec.Code != http.StatusMethodNotAllowed {
				t.Errorf("%s %s: %d", method, target, rec.Code)
			}
		}
	}
}

func TestTheStatusAndTheFoldersAreCachedPerPerson(t *testing.T) {
	r := inbox()
	e := newEnv(t, r)
	una, owner := e.session(eeUna), e.session(eeOwner)
	for i := 0; i < 3; i++ {
		e.get(base+"/api/status", una)
		e.get(base+"/api/folders", una)
		e.get(base+"/api/status", owner)
		e.get(base+"/api/folders", owner)
	}
	if r.statusCalls != 1 || len(r.countScopes) != 1 || len(r.foldScopes) != 2 {
		t.Errorf("one question per person and kind: status %d, count %d, folders %d", r.statusCalls, len(r.countScopes), len(r.foldScopes))
	}
	var a, b []folderDTO
	decode(t, e.get(base+"/api/folders", una), &a)
	decode(t, e.get(base+"/api/folders", owner), &b)
	if len(a) != 1 || a[0].Path != `box\Inbox\Una` || len(b) != 1 || b[0].Path != `box\Inbox` {
		t.Errorf("the answer of one person is never given to another: %+v %+v", a, b)
	}

	// two people with different addresses do not share an entry either
	e.users.set(eeNoMel, func(a *accounts.Account) { a.Email = "cleo@example.com" })
	var st personStatusDTO
	decode(t, e.get(base+"/api/status", e.session(eeNoMel)), &st)
	if st.Visible != 12 {
		t.Errorf("a person with another address is counted for themselves: %+v", st)
	}
	decode(t, e.get(base+"/api/status", una), &st)
	if st.Visible != 3 {
		t.Errorf("%+v", st)
	}
}

func TestOnlyTheAllowedHostsAreAnswered(t *testing.T) {
	e := newEnv(t, inbox(), func(o *Options) { o.AllowedHosts = []string{"Mail.Example.com", "mail2.example.com"} })
	for host, want := range map[string]int{
		"mail.example.com":      http.StatusSeeOther,
		"MAIL.example.com:8443": http.StatusSeeOther,
		"mail2.example.com":     http.StatusSeeOther,
		"evil.example":          http.StatusForbidden,
		"mail.example.com.evil": http.StatusForbidden,
		"127.0.0.1:8765":        http.StatusForbidden, // a sign-in does not make the loopback address special
		"":                      http.StatusForbidden,
		"mail.example.com@evil": http.StatusForbidden,
		"[::1]:8765":            http.StatusForbidden,
		// a text that only looks like an allowed name is not one
		"mail.example.com:80@evil":  http.StatusForbidden,
		"mail.example.com:bogus":    http.StatusForbidden,
		"mail.example.com:":         http.StatusForbidden,
		"[mail.example.com]":        http.StatusForbidden,
		"[[mail.example.com]]:8443": http.StatusForbidden,
	} {
		req := httptest.NewRequest(http.MethodGet, base+"/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Host %q: %d, want %d", host, rec.Code, want)
		}
	}
	// without a list every name is answered: the proxy and the sign-in are what protect the page
	open := newEnv(t, inbox())
	req := httptest.NewRequest(http.MethodGet, base+"/", nil)
	req.Host = "whatever.example"
	rec := httptest.NewRecorder()
	open.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("no list: %d", rec.Code)
	}
}

func TestTheLoginPage(t *testing.T) {
	e := newEnv(t, inbox())

	page := e.get(base+"/login?next="+url.QueryEscape(base+"/help"), "").Body.String()
	for _, want := range []string{`id="login-form"`, `data-next="` + base + `/help"`, `name="password"`, `/maillens/static/login.js`} {
		if !strings.Contains(page, want) {
			t.Errorf("the login page lacks %s", want)
		}
	}
	if strings.Contains(page, "sso-login") {
		t.Error("no Windows sign-in is offered when none is set up")
	}
	if strings.Contains(page, "Hello") || strings.Contains(page, `class="ml-userbox"`) {
		t.Error("the login page shows no person")
	}
	if strings.Contains(page, "data-tour-start") || strings.Contains(page, "tour.js") {
		t.Error("the login page has no guide")
	}

	// an address that leaves the site becomes the start page
	for _, next := range []string{"https://evil.example/", "//evil.example/", "/elsewhere", base + "/../x", `\\evil`, base + "//evil"} {
		p := e.get(base+"/login?next="+url.QueryEscape(next), "").Body.String()
		if !strings.Contains(p, `data-next="`+base+`/"`) {
			t.Errorf("next %q is not kept", next)
		}
	}
	for q, want := range map[string]string{"signed_out=1": "signed out", "expired=1": "expired", "error=no_access": "not active", "error=unavailable": "cannot be reached"} {
		if p := e.get(base+"/login?"+q, "").Body.String(); !strings.Contains(p, want) {
			t.Errorf("%s: the page does not say %q", q, want)
		}
	}

	// somebody who is signed in goes where they wanted to go, unless they have just signed out
	sid := e.session(eeUna)
	rec := e.get(base+"/login?next="+url.QueryEscape(base+"/help"), sid)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != base+"/help" {
		t.Errorf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := e.get(base+"/login?signed_out=1", sid); rec.Code != 200 {
		t.Errorf("signed_out: %d", rec.Code)
	}

	// no password and no Windows sign-in: the page says so
	bare := auth.NewService(auth.Settings{BasePath: base, Authorizer: &access.Resolver{Users: &fakeUsers{}, OwnerEmail: "owner@example.com"}})
	s, err := New(Options{Reader: inbox(), BasePath: base, Auth: bare})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+"/login", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "not set up") || strings.Contains(rec.Body.String(), "login-form") {
		t.Errorf("%d", rec.Code)
	}
}

func TestWithoutASignInThereIsNoLoginPage(t *testing.T) {
	h := newLocal(t, &fakeReader{})
	rec := get(t, h, local, "/login?next=/help")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Errorf("%d %q", rec.Code, rec.Header().Get("Location"))
	}
	page := get(t, h, local, "/").Body.String()
	if strings.Contains(page, "ml-userbox") || strings.Contains(page, "data-logout") {
		t.Error("the page has nobody to show or to sign out")
	}
}

func TestTheLogHoldsWhoAskedAndNeverWhatTheyTyped(t *testing.T) {
	r := inbox()
	r.searchErr = errors.New("the database is down")
	r.msgErr = errors.New("the database is down")
	e := newEnv(t, r)
	sid := e.session(eeUna)
	e.get(base+"/api/search?q="+url.QueryEscape("merger secrets")+"&from=ceo%40example.com&folder=Private", sid)
	e.get(base+"/api/message/9", sid)

	logged := e.log.String()
	if !strings.Contains(logged, "ee="+eeUna) || !strings.Contains(logged, "what=search") || !strings.Contains(logged, "what=message") {
		t.Errorf("the log says who asked and what for:\n%s", logged)
	}
	for _, private := range []string{"merger", "secrets", "ceo@example.com", "Private", "una@example.com", "Una@Example.com", "Hello", "Hi there"} {
		if strings.Contains(logged, private) {
			t.Errorf("the log holds %q:\n%s", private, logged)
		}
	}
}

func TestTheSessionCookieAndTheLanguageCookieStayBelowTheBasePath(t *testing.T) {
	e := newEnv(t, inbox())
	rec := e.get(base+"/api/status", e.session(eeOwner), "X-Forwarded-Proto", "https")
	var found bool
	for _, c := range rec.Result().Cookies() {
		if c.Name == "maillens_session" {
			found = true
			if c.Path != base+"/" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
				t.Errorf("the session cookie: %+v", c)
			}
		}
	}
	if !found {
		t.Error("a request refreshes the session cookie")
	}
	rec = e.get(base+"/lang?set=zh&next="+url.QueryEscape(base+"/help"), "", "X-Forwarded-Proto", "https")
	var lang *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "maillens_lang" {
			lang = c
		}
	}
	if lang == nil || lang.Value != "zh" || lang.Path != base+"/" || !lang.Secure || rec.Header().Get("Location") != base+"/help" {
		t.Errorf("language: %+v %q", lang, rec.Header().Get("Location"))
	}
	if rec = e.get(base+"/lang?set=zh", ""); func() bool {
		for _, c := range rec.Result().Cookies() {
			if c.Name == "maillens_lang" && c.Secure {
				return true
			}
		}
		return false
	}() {
		t.Error("a page that is not served over TLS gets a cookie that works without it")
	}
	rec = e.get(base+"/lang?set=klingon&next="+url.QueryEscape("https://evil.example/"), "")
	if len(rec.Result().Cookies()) != 0 || rec.Header().Get("Location") != base+"/" {
		t.Errorf("an unknown language and an address of another site change nothing: %v %q", rec.Result().Cookies(), rec.Header().Get("Location"))
	}
}

func TestTheClockOfThePageIsTheFooterYear(t *testing.T) {
	e := newEnv(t, inbox(), func(o *Options) { o.Now = func() time.Time { return time.Date(2031, 5, 1, 0, 0, 0, 0, time.UTC) } })
	if page := e.get(base+"/", e.session(eeOwner)).Body.String(); !strings.Contains(page, "© 2026-2031 All") || !strings.Contains(page, "v9.9.9") {
		t.Error("the footer says the years and the version")
	}
	// in the year the page was made there is one year, not a range of one
	for _, now := range []time.Time{time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC), time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)} {
		e := newEnv(t, inbox(), func(o *Options) { o.Now = func() time.Time { return now } })
		page := e.get(base+"/login", "").Body.String()
		if !strings.Contains(page, "© 2026 All") || strings.Contains(page, "2026-2026") {
			t.Errorf("the footer in %d: %s", now.Year(), page[strings.Index(page, "Powered by"):][:80])
		}
	}
}
