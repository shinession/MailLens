package web

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

// fakeReader is the database: a few invented messages, the answers a test wants, and a record of what it was asked.
type fakeReader struct {
	mu sync.Mutex

	msgs  map[int64]model.Message // Message and MessageAttachments find them here, inside the scope only
	atts  map[int64][]model.AttachmentRef
	htmls map[int64]model.MessageHTML // what MessageHTML gives, for a message that is in the scope

	searchRes   model.SearchResult
	searchErr   error
	msgErr      error
	attsErr     error
	status      model.Status
	folders     []model.FolderCount
	countFor    map[string]int64 // by the key of the scope; the default is 7
	foldersFor  map[string][]model.FolderCount
	searchCalls []model.SearchParams
	msgScopes   []model.Scope
	attScopes   []model.Scope
	countScopes []model.Scope
	foldScopes  []model.Scope
	htmlScopes  []model.Scope
	statusCalls int

	statusScopes []model.Scope
}

func inScope(sc model.Scope, m model.Message) bool {
	if sc.All {
		return true
	}
	have := map[string]bool{}
	for _, a := range m.People() {
		have[a] = true
	}
	for _, a := range sc.Addrs {
		if have[model.NormalizeAddress(a)] {
			return true
		}
	}
	return false
}

func (f *fakeReader) Search(_ context.Context, p model.SearchParams) (model.SearchResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.searchCalls = append(f.searchCalls, p)
	res := f.searchRes
	res.Hits = append([]model.Hit(nil), f.searchRes.Hits...)
	for i := range res.Hits { // like the database: a hit is the person's own when they own the mailbox
		if res.Hits[i].Mailbox == 0 && !res.Hits[i].Own {
			res.Hits[i].Own = p.Scope.Owns(0)
		}
	}
	return res, f.searchErr
}

func (f *fakeReader) Message(_ context.Context, id int64, sc model.Scope) (model.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgScopes = append(f.msgScopes, sc)
	if f.msgErr != nil {
		return model.Message{}, f.msgErr
	}
	m, ok := f.msgs[id]
	if !ok || !inScope(sc, m) {
		return model.Message{}, store.ErrNotFound
	}
	if m.RecipientList == nil && m.RecipientsRead { // the index keeps the recipients of the last good read to show them
		m.RecipientList = m.Recipients
	}
	m.HasHTML = m.HasHTML || f.htmls[id].HTML != ""
	m.Own = sc.Owns(m.Mailbox) // like the database
	return m, nil
}

func (f *fakeReader) MessageHTML(_ context.Context, id int64, sc model.Scope) (model.MessageHTML, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.htmlScopes = append(f.htmlScopes, sc)
	if f.msgErr != nil {
		return model.MessageHTML{}, f.msgErr
	}
	if m, ok := f.msgs[id]; !ok || !inScope(sc, m) {
		return model.MessageHTML{}, store.ErrNotFound
	}
	return f.htmls[id], nil
}

func (f *fakeReader) MessageAttachments(_ context.Context, id int64, sc model.Scope) ([]model.AttachmentRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attScopes = append(f.attScopes, sc)
	if f.attsErr != nil {
		return nil, f.attsErr
	}
	if m, ok := f.msgs[id]; !ok || !inScope(sc, m) {
		return nil, nil
	}
	return f.atts[id], nil
}

func (f *fakeReader) Status(_ context.Context, sc model.Scope) (model.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.statusCalls++
	f.statusScopes = append(f.statusScopes, sc)
	if !sc.All { // like the database: the state of the index is for the owner of the mailbox
		return model.Status{}, store.ErrOwnerOnly
	}
	return f.status, nil
}

func (f *fakeReader) Count(_ context.Context, sc model.Scope) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.countScopes = append(f.countScopes, sc)
	if n, ok := f.countFor[scopeKey(sc)]; ok {
		return n, nil
	}
	return 7, nil
}

func (f *fakeReader) Folders(_ context.Context, sc model.Scope) ([]model.FolderCount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.foldScopes = append(f.foldScopes, sc)
	if fs, ok := f.foldersFor[scopeKey(sc)]; ok {
		return fs, nil
	}
	return f.folders, nil
}

// asked is the number of calls of every kind that the database has seen.
func (f *fakeReader) asked() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.searchCalls) + len(f.msgScopes) + len(f.attScopes) + len(f.countScopes) + len(f.foldScopes) + len(f.htmlScopes) + f.statusCalls
}

var _ store.Reader = (*fakeReader)(nil)

const local = "127.0.0.1:8765"

func get(t *testing.T, h http.Handler, host, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// newLocal is the page without a sign-in: loopback only, and the person is the owner of the mailbox.
func newLocal(t *testing.T, r *fakeReader, opts ...func(*Options)) http.Handler {
	t.Helper()
	opt := Options{Reader: r, PageSize: 25, Version: "9.9.9", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, f := range opts {
		f(&opt)
	}
	s, err := New(opt)
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

func TestSearchPassesTheParametersOn(t *testing.T) {
	r := &fakeReader{}
	h := newLocal(t, r)
	rec := get(t, h, local, "/api/search?q=invoice+-lunch&from=jane&since=2026-01-15&until=2026-01-20&folder=box%5CInbox&attach=1&sort=date&page=3")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	p := r.searchCalls[0]
	if p.Query != "invoice -lunch" || p.From != "jane" || p.Folder != `box\Inbox` || !p.Attachments || p.Sort != "date" {
		t.Errorf("params: %+v", p)
	}
	if want := time.Date(2026, 1, 15, 0, 0, 0, 0, time.Local); !p.Since.Equal(want) {
		t.Errorf("since %v, want %v", p.Since, want)
	}
	if want := time.Date(2026, 1, 21, 0, 0, 0, 0, time.Local); !p.Until.Equal(want) {
		t.Errorf("until %v: the end day itself is included, so the limit is the start of the next day (%v)", p.Until, want)
	}
	if p.Limit != 25 || p.Offset != 50 {
		t.Errorf("page 3 of 25: limit %d offset %d", p.Limit, p.Offset)
	}
	if !p.Scope.All {
		t.Errorf("without a sign-in the person is the owner of the mailbox: %+v", p.Scope)
	}

	get(t, h, local, "/api/search")
	last := r.searchCalls[len(r.searchCalls)-1]
	if last.Sort != "relevance" || last.Offset != 0 || !last.Since.IsZero() {
		t.Errorf("defaults: %+v", last)
	}
}

func TestSearchResponseEscapesTheSnippet(t *testing.T) {
	r := &fakeReader{searchRes: model.SearchResult{
		Hits: []model.Hit{{
			ID: 7, Subject: "Invoice", SenderName: "Jane", SenderEmail: "jane@example.com",
			ReceivedAt: time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC), FolderPath: `box\Inbox`, HasAttachments: true, SizeBytes: 1234, EntryID: "ENTRY",
			Snippet: "see <script>alert(1)</script>\n  " + model.MarkStart + "invoice" + model.MarkEnd + " & \"more\"",
		}},
		HasMore: true, Truncated: true, Took: 42 * time.Millisecond,
	}}
	rec := get(t, newLocal(t, r), local, "/api/search?q=invoice")
	var out searchResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Hits) != 1 || !out.HasMore || !out.Truncated || out.TookMS != 42 || out.Page != 1 {
		t.Fatalf("response: %+v", out)
	}
	h := out.Hits[0]
	if h.ID != 7 || h.ReceivedAt != "2026-11-20T09:30:00Z" || h.Folder != `box\Inbox` || !h.HasAttachments {
		t.Errorf("hit: %+v", h)
	}
	if strings.Contains(h.SnippetHTML, "<script>") || !strings.Contains(h.SnippetHTML, "&lt;script&gt;") {
		t.Errorf("mail text must never become markup: %s", h.SnippetHTML)
	}
	if !strings.Contains(h.SnippetHTML, "<mark>invoice</mark>") || !strings.Contains(h.SnippetHTML, "&amp;") || strings.Contains(h.SnippetHTML, "\n") {
		t.Errorf("marks, entities and whitespace: %s", h.SnippetHTML)
	}
}

func TestSearchRejectsBadInput(t *testing.T) {
	r := &fakeReader{}
	h := newLocal(t, r)
	bad := []string{
		"/api/search?since=2026-13-45",
		"/api/search?until=yesterday",
		"/api/search?page=0",
		"/api/search?page=abc",
		"/api/search?page=" + strconv.Itoa(maxPage+1),
		"/api/search?q=" + strings.Repeat("a", maxQueryChars+1),
		"/api/search?from=" + strings.Repeat("b", maxFieldChars+1),
	}
	for _, target := range bad {
		rec := get(t, h, local, target)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%.60s: status %d, want 400", target, rec.Code)
		}
		var e map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &e); err != nil || e["error"] == "" || e["code"] != "bad_request" {
			t.Errorf("%.60s: an error has a text and a code: %s", target, rec.Body)
		}
	}
	if r.asked() != 0 {
		t.Error("a request that is not valid never reaches the database")
	}
}

func TestOnlyLoopbackHostsAreAnsweredWithoutASignIn(t *testing.T) {
	h := newLocal(t, &fakeReader{})
	for _, host := range []string{"evil.example", "evil.example:8765", "127.0.0.1.evil.example", "192.168.1.5:8765", "10.0.0.1"} {
		if rec := get(t, h, host, "/api/status"); rec.Code != http.StatusForbidden {
			t.Errorf("Host %q: status %d, want 403", host, rec.Code)
		}
	}
	for _, host := range []string{"127.0.0.1:8765", "localhost:8765", "localhost", "[::1]:8765", "127.0.0.2:80"} {
		if rec := get(t, h, host, "/api/status"); rec.Code != http.StatusOK {
			t.Errorf("Host %q: status %d, want 200", host, rec.Code)
		}
	}
	// a Host that only looks like a loopback name is not one
	for _, host := range []string{"localhost:bogus", "localhost:", "localhost:0", "localhost:99999", "[localhost]", "[[127.0.0.1]]", "localhost:80@evil", "localhost@evil", "127.0.0.1:80@evil", "[::1%25lo]:80", "::1%lo", "127.0.0.1:"} {
		if rec := get(t, h, host, "/api/status"); rec.Code != http.StatusForbidden {
			t.Errorf("Host %q: status %d, want 403", host, rec.Code)
		}
	}
	// a list of allowed hosts does not open a page that has no sign-in
	open := newLocal(t, &fakeReader{}, func(o *Options) { o.AllowedHosts = []string{"mail.example.com"} })
	if rec := get(t, open, "mail.example.com", "/api/status"); rec.Code != http.StatusForbidden {
		t.Errorf("without a sign-in the list of hosts changes nothing: %d", rec.Code)
	}
}

func TestErrorsDoNotLeakInternals(t *testing.T) {
	r := &fakeReader{searchErr: errors.New(`pq: password authentication failed for user "mailuser42" at host db1.internal`)}
	rec := get(t, newLocal(t, r), local, "/api/search?q=x")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	for _, leak := range []string{"password", "db1", "mailuser42", "pq:"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the response leaks %q: %s", leak, rec.Body)
		}
	}
	if !strings.Contains(rec.Body.String(), "failed") {
		t.Errorf("the browser is still told that it failed: %s", rec.Body)
	}
}

func msg9() model.Message {
	return model.Message{
		ID: 9, Meta: model.Meta{EntryID: "ENTRY", Subject: "Hello", SenderName: "Jane", SenderEmail: "jane@example.com", ToNames: "Me", CcNames: "Ben", ReceivedAt: time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC), FolderPath: `box\Inbox`, HasAttachments: true, SizeBytes: 55},
		Content: model.Content{Body: "Hi there", AttachmentNames: "a.pdf", BccNames: "Cleo", RecipientsRead: true,
			Recipients: []model.Recipient{{Kind: model.RcptTo, Name: "Me", Address: "me@example.com"}, {Kind: model.RcptBcc, Name: "Cleo", Address: "cleo@example.com"}}},
		BccAddrs: []string{"cleo@example.com"},
	}
}

func TestMessageEndpoint(t *testing.T) {
	r := &fakeReader{msgs: map[int64]model.Message{9: msg9()}}
	h := newLocal(t, r)
	rec := get(t, h, local, "/api/message/9")
	var m messageDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || rec.Code != 200 {
		t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	if m.Subject != "Hello" || m.Body != "Hi there" || m.Attachments != "a.pdf" || m.OpenOutlook || m.BodyCut || m.Cc != "Ben" {
		t.Errorf("message: %+v", m)
	}
	if m.Bcc != "Cleo" {
		t.Errorf("the owner sees the Bcc list: %q", m.Bcc)
	}

	for _, id := range []string{"abc", "0", "-5", "1.5"} {
		if rec := get(t, h, local, "/api/message/"+id); rec.Code != http.StatusBadRequest {
			t.Errorf("id %q: status %d, want 400", id, rec.Code)
		}
	}
	if rec := get(t, h, local, "/api/message/10"); rec.Code != http.StatusNotFound {
		t.Errorf("a message that is not there: status %d, want 404", rec.Code)
	}

	big := msg9()
	big.Body = strings.Repeat("é", viewMaxBytes) // 2 bytes each: twice the limit
	r.msgs[9] = big
	rec = get(t, h, local, "/api/message/9")
	var cut messageDTO
	_ = json.Unmarshal(rec.Body.Bytes(), &cut)
	if !cut.BodyCut || len(cut.Body) > viewMaxBytes || strings.ContainsRune(cut.Body, '�') {
		t.Errorf("a huge body is cut for the view, on a character boundary: %d bytes, cut=%v", len(cut.Body), cut.BodyCut)
	}

	broken := msg9()
	broken.FetchError = "cannot be opened"
	r.msgs[9] = broken
	var f messageDTO
	_ = json.Unmarshal(get(t, h, local, "/api/message/9").Body.Bytes(), &f)
	if !f.FetchFailed || f.FetchError != "cannot be opened" {
		t.Errorf("the owner is told what went wrong: %+v", f)
	}
}

func TestStatusAndFoldersAreCached(t *testing.T) {
	r := &fakeReader{
		status:  model.Status{Messages: 5, DBSizeBytes: 1000, RecipientsPending: 4, LastRun: &model.RunRecord{Added: 3, Deleted: 1, FinishedAt: time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)}},
		folders: []model.FolderCount{{Path: `box\Inbox`, Count: 5}},
	}
	h := newLocal(t, r)
	for i := 0; i < 3; i++ {
		get(t, h, local, "/api/status")
		get(t, h, local, "/api/folders")
	}
	if r.statusCalls != 1 || len(r.foldScopes) != 1 {
		t.Errorf("the database is asked once: status %d, folders %d", r.statusCalls, len(r.foldScopes))
	}
	var st statusDTO
	_ = json.Unmarshal(get(t, h, local, "/api/status").Body.Bytes(), &st)
	if !st.Admin || st.Messages != 5 || st.Visible != 5 || st.RecipientsPending != 4 || st.LastRun == nil || st.LastRun.Added != 3 || st.LastRun.FinishedAt != "2026-11-22T08:00:00Z" {
		t.Errorf("status: %+v", st)
	}
	var fs []folderDTO
	_ = json.Unmarshal(get(t, h, local, "/api/folders").Body.Bytes(), &fs)
	if len(fs) != 1 || fs[0].Path != `box\Inbox` || fs[0].Count != 5 {
		t.Errorf("folders: %+v", fs)
	}
}

func TestACacheEntryExpiresAndTheCacheStaysSmall(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	r := &fakeReader{status: model.Status{Messages: 1}}
	h := newLocal(t, r, func(o *Options) { o.Now = func() time.Time { return now } })
	get(t, h, local, "/api/status")
	now = now.Add(29 * time.Second)
	get(t, h, local, "/api/status")
	if r.statusCalls != 1 {
		t.Errorf("younger than the lifetime: %d calls", r.statusCalls)
	}
	now = now.Add(2 * time.Second)
	get(t, h, local, "/api/status")
	if r.statusCalls != 2 {
		t.Errorf("older than the lifetime: %d calls", r.statusCalls)
	}

	var c ttlCache[int]
	c.ttl, c.max = time.Hour, 3
	for i := 0; i < 20; i++ {
		_, _ = c.get(string(rune('a'+i)), now, func() (int, error) { return i, nil })
		if len(c.m) > 3 {
			t.Fatalf("the cache holds %d entries, its limit is 3", len(c.m))
		}
	}
	if _, err := c.get("fails", now, func() (int, error) { return 0, errors.New("no") }); err == nil || len(c.m) > 3 {
		t.Errorf("a failed load is no entry: %v", err)
	}
}

func TestPageStaticFilesAndSecurityHeaders(t *testing.T) {
	h := newLocal(t, &fakeReader{})

	rec := get(t, h, local, "/")
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(rec.Body.String(), "MailLens") {
		t.Errorf("index: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	for name, want := range map[string]string{
		"Cache-Control":           "no-store",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
		"Content-Security-Policy": "default-src 'self'",
	} {
		if got := rec.Header().Get(name); !strings.Contains(got, want) {
			t.Errorf("header %s = %q, want it to contain %q", name, got, want)
		}
	}
	for _, want := range []string{"img-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'self'"} {
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), want) {
			t.Errorf("the policy lacks %s: %s", want, rec.Header().Get("Content-Security-Policy"))
		}
	}
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("no CORS header: other sites must not be able to read the answers")
	}

	for _, c := range []struct{ path, typ, contains string }{
		{"/static/search.js", "text/javascript", "use strict"},
		{"/static/shell.js", "text/javascript", "use strict"},
		{"/static/tour.js", "text/javascript", "use strict"},
		{"/static/login.js", "text/javascript", "use strict"},
		{"/static/theme-init.js", "text/javascript", "use strict"},
		{"/static/shell.css", "text/css", "--accent"},
		{"/static/search.css", "text/css", ".ml-viewer"},
		{"/static/icons.svg", "image/svg+xml", "<symbol"},
	} {
		rec := get(t, h, local, c.path)
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), c.typ) || !strings.Contains(rec.Body.String(), c.contains) {
			t.Errorf("%s: %d %q", c.path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Cache-Control") != "no-cache" {
			t.Errorf("%s: the files are checked again for every release, not kept: %q", c.path, rec.Header().Get("Cache-Control"))
		}
	}
	for _, path := range []string{"/nope", "/static/", "/static/nope.js", "/static/../server.go", "/templates/layout.html"} {
		// the server cleans a path with .. in it by redirecting to the cleaned address, which holds nothing either
		if rec := get(t, h, local, path); rec.Code != http.StatusNotFound && rec.Code != http.StatusMovedPermanently && rec.Code != http.StatusTemporaryRedirect {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	post := httptest.NewRequest(http.MethodPost, "/api/search", nil)
	post.Host = local
	prec := httptest.NewRecorder()
	h.ServeHTTP(prec, post)
	if prec.Code != http.StatusMethodNotAllowed {
		t.Errorf("the interface only reads: POST gave %d", prec.Code)
	}
}

// svgElements are the elements the drawings may use: shapes, colours and the symbols of the icon sprite, nothing that
// can run or load.
var svgElements = map[string]bool{
	"svg": true, "title": true, "defs": true, "linearGradient": true, "stop": true, "rect": true, "path": true, "symbol": true,
}

// loadsFromOutside finds what could make a browser load something: @import, and any url() that is not a reference
// to an id of the same file.
var loadsFromOutside = regexp.MustCompile(`(?i)@import|url\(\s*["']?\s*[^#"'\s)]`)

// drawingProblems says what is wrong with an SVG file that the page may serve. It must be well-formed XML with an svg
// root and may only hold drawing elements: no style sheet and no style attribute (the Content-Security-Policy of the
// page forbids inline styles, and a drawing that relies on one is drawn in black when it is opened on its own), no
// event attribute, no processing instruction, no reference to another file.
func drawingProblems(body string) []string {
	var problems []string
	if loadsFromOutside.MatchString(body) {
		problems = append(problems, "loads something from outside")
	}
	dec := xml.NewDecoder(strings.NewReader(body))
	root := ""
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return append(problems, "is not well-formed XML: "+err.Error())
		}
		switch el := tok.(type) {
		case xml.ProcInst:
			if el.Target != "xml" { // the XML declaration is harmless; <?xml-stylesheet ...?> is not
				problems = append(problems, "has a processing instruction ("+el.Target+")")
			}
		case xml.StartElement:
			if root == "" {
				root = el.Name.Local
			}
			if !svgElements[el.Name.Local] {
				problems = append(problems, "has <"+el.Name.Local+">, which is not a drawing element")
			}
			for _, a := range el.Attr {
				n := a.Name.Local
				if strings.HasPrefix(n, "on") || n == "style" || (n == "href" && !strings.HasPrefix(a.Value, "#")) {
					problems = append(problems, "has the attribute "+n+" on <"+el.Name.Local+">")
				}
			}
		}
	}
	if root != "svg" {
		problems = append(problems, "has the root element "+root+", not svg")
	}
	return problems
}

func TestLogoIconsAndFaviconAreServedAndAreOnlyDrawings(t *testing.T) {
	h := newLocal(t, &fakeReader{})
	index := get(t, h, local, "/").Body.String()
	for _, want := range []string{
		`rel="icon" type="image/svg+xml" href="/static/favicon.svg"`,
		`class="ml-logo ml-logo-light" src="/static/logo.svg"`,
		`class="ml-logo ml-logo-dark" src="/static/logo-dark.svg"`,
		`href="/static/icons.svg#sun"`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("the page does not contain %s", want)
		}
	}
	for _, name := range []string{"logo.svg", "logo-dark.svg", "favicon.svg", "icons.svg"} {
		rec := get(t, h, local, "/static/"+name)
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/svg+xml") {
			t.Errorf("%s: %d %q", name, rec.Code, rec.Header().Get("Content-Type"))
			continue
		}
		for _, p := range drawingProblems(rec.Body.String()) {
			t.Errorf("%s %s", name, p)
		}
	}
}

func TestEveryIconTheTemplatesUseIsInTheSprite(t *testing.T) {
	sprite := get(t, newLocal(t, &fakeReader{}), local, "/static/icons.svg").Body.String()
	used := map[string]bool{}
	for _, f := range []string{"layout.html", "login.html", "search.html", "help.html"} {
		b, err := embedded.ReadFile("templates/" + f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`\.Icon "([a-z-]+)"`).FindAllStringSubmatch(string(b), -1) {
			used[m[1]] = true
		}
	}
	// the marks of the results are drawn by the script of the search page
	js, err := embedded.ReadFile("static/search.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`'(arrow-[a-z]+)'`).FindAllStringSubmatch(string(js), -1) {
		used[m[1]] = true
	}
	if len(used) < 5 || !used["arrow-out"] || !used["arrow-in"] {
		t.Fatalf("the templates and the script use icons: %v", used)
	}
	for name := range used {
		if !strings.Contains(sprite, `<symbol id="`+name+`"`) {
			t.Errorf("icon %q is used and is not in icons.svg", name)
		}
	}
}

func TestDrawingCheckCatchesWhatCouldRunOrLoad(t *testing.T) {
	const svg = `xmlns="http://www.w3.org/2000/svg"`
	if p := drawingProblems(`<svg ` + svg + `><defs><linearGradient id="g"><stop offset="0"/></linearGradient></defs><rect fill="url(#g)"/></svg>`); len(p) != 0 {
		t.Fatalf("a plain drawing is flagged: %v", p)
	}
	if p := drawingProblems(`<svg ` + svg + `><symbol id="a"><path d="M0 0"/></symbol></svg>`); len(p) != 0 {
		t.Fatalf("a sprite is flagged: %v", p)
	}
	bad := map[string]string{
		"script":             `<svg ` + svg + `><script>alert(1)</script></svg>`,
		"style element":      `<svg ` + svg + `><style>rect{fill:red}</style><rect/></svg>`,
		"style attribute":    `<svg ` + svg + `><rect style="fill:red"/></svg>`,
		"event attribute":    `<svg ` + svg + `><rect onclick="x()"/></svg>`,
		"external href":      `<svg ` + svg + ` xmlns:xlink="http://www.w3.org/1999/xlink"><rect xlink:href="https://example.com/x"/></svg>`,
		"plain url":          `<svg ` + svg + `><rect fill="url(http://example.com/x)"/></svg>`,
		"quoted url":         `<svg ` + svg + `><rect fill="url('https://example.com/x')"/></svg>`,
		"protocol relative":  `<svg ` + svg + `><rect fill="url( //example.com/x)"/></svg>`,
		"import in capitals": `<svg ` + svg + `><rect/>@IMPORT</svg>`,
		"style sheet":        `<?xml-stylesheet href="x.css"?><svg ` + svg + `/>`,
		"image element":      `<svg ` + svg + `><image href="x.png"/></svg>`,
		"foreignObject":      `<svg ` + svg + `><foreignObject/></svg>`,
		"not svg":            `<html/>`,
		"not well-formed":    `<svg ` + svg + `><rect></svg>`,
	}
	for name, body := range bad {
		if len(drawingProblems(body)) == 0 {
			t.Errorf("not caught: %s", name)
		}
	}
}

func TestSnippetHTML(t *testing.T) {
	cases := map[string]string{
		"plain text":     "plain text",
		"a   b\n\tc":     "a b c",
		`<b>"x"</b> & y`: "&lt;b&gt;&#34;x&#34;&lt;/b&gt; &amp; y",
		"x " + model.MarkStart + "hit" + model.MarkEnd + " y": "x <mark>hit</mark> y",
		"": "",
	}
	for in, want := range cases {
		if got := SnippetHTML(in); got != want {
			t.Errorf("SnippetHTML(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAPortThatIsTakenIsReportedAtOnce(t *testing.T) {
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	if ln, err := Listen(taken.Addr().String()); err == nil {
		ln.Close()
		t.Error("a port in use must be reported")
	} else if !strings.Contains(err.Error(), "web.listen") {
		t.Errorf("the message must say which setting to change: %v", err)
	}
}

func TestANewServerNeedsADatabase(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Error("a page without a database is a mistake of the program")
	}
}
