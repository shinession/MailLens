package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/attach"
	"maillens/internal/model"
)

// a real 1 x 1 PNG
var png1x1 = mustDecode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg==")

func mustDecode(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// pictureFolder makes an attachment folder and stores the given files in it (as png files); the UIDs come back in order.
func pictureFolder(t *testing.T, contents ...[]byte) (*attach.Dir, []string) {
	t.Helper()
	dir, err := attach.Open(filepath.Join(t.TempDir(), "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	var uids []string
	for _, c := range contents {
		tmp, _ := dir.TempPath()
		if err := os.WriteFile(tmp, c, 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := dir.Commit(tmp, "png")
		if err != nil {
			t.Fatal(err)
		}
		uids = append(uids, st.UID)
	}
	return dir, uids
}

// mailWithLayout is the message 9 of the tests with a layout that has a picture of its own, one of the web, and a script.
func mailWithLayout(uid string) *fakeReader {
	r := &fakeReader{msgs: map[int64]model.Message{9: msg9()}}
	r.htmls = map[int64]model.MessageHTML{9: {
		HTML: `<html><body><p>Hello <img src="cid:logo@x" width=1> <img src="http://evil.example/track.gif"></p><script>alert(1)</script>` +
			`<a href="javascript:alert(2)">x</a><a href="https://example.com/page">y</a></body></html>`,
		Inline: []model.InlineRef{{ContentID: "logo@x", UID: uid, Size: int64(len(png1x1))}},
	}}
	return r
}

func TestTheMessageIsShownInADocumentOfItsOwnWithItsPicturesInside(t *testing.T) {
	dir, uids := pictureFolder(t, png1x1)
	r := mailWithLayout(uids[0])
	h := newLocal(t, r, withFiles(dir))

	var m messageDTO
	if err := json.Unmarshal(get(t, h, local, "/api/message/9").Body.Bytes(), &m); err != nil || m.HTMLURL != "/api/message/9/html" {
		t.Fatalf("the message says where its layout is: %q %v", m.HTMLURL, err)
	}
	rec := get(t, h, local, m.HTMLURL)
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	doc := rec.Body.String()
	if !strings.HasPrefix(doc, "<!doctype html>") || !strings.Contains(doc, `<img src="data:image/png;base64,`) || !strings.Contains(doc, "Hello") {
		t.Errorf("the document holds the text and the picture of the mail:\n%s", doc)
	}
	for _, bad := range []string{"<script", "alert(", "evil.example", "javascript:"} {
		if strings.Contains(doc, bad) {
			t.Errorf("the document holds %q:\n%s", bad, doc)
		}
	}
	if !strings.Contains(doc, `href="https://example.com/page" target="_blank" rel="noopener noreferrer"`) {
		t.Errorf("a link opens in a new tab:\n%s", doc)
	}
	if !strings.Contains(doc, "Pictures from other websites are not loaded.") {
		t.Errorf("the page says why a picture is missing:\n%s", doc)
	}
	if r.htmlScopes[0].All != true {
		t.Errorf("the owner's scope: %+v", r.htmlScopes)
	}
}

// The document of a mail is the one place where somebody else's markup is shown, so the browser is told to trust none of
// it, and it is the one page that may be framed.
func TestTheDocumentOfAMailGetsThePolicyThatKeepsItInItsPlace(t *testing.T) {
	dir, uids := pictureFolder(t, png1x1)
	h := newLocal(t, mailWithLayout(uids[0]), withFiles(dir))
	page, doc := get(t, h, local, "/api/message/9"), get(t, h, local, "/api/message/9/html")

	if got := page.Header().Get("X-Frame-Options"); got != "DENY" || !strings.Contains(page.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Errorf("every other answer may not be framed: %q %q", got, page.Header().Get("Content-Security-Policy"))
	}
	csp := doc.Header().Get("Content-Security-Policy")
	for _, want := range []string{"default-src 'none'", "img-src data:", "style-src 'unsafe-inline'", "frame-ancestors 'self'", "base-uri 'none'", "form-action 'none'",
		"sandbox allow-popups allow-popups-to-escape-sandbox"} {
		if !strings.Contains(csp, want) {
			t.Errorf("the policy lacks %q: %s", want, csp)
		}
	}
	for _, never := range []string{"script-src", "'unsafe-eval'", "allow-scripts", "allow-same-origin", "allow-top-navigation", "allow-forms", "connect-src", "https:", "http:"} {
		if strings.Contains(csp, never) {
			t.Errorf("the policy must not hold %q: %s", never, csp)
		}
	}
	for header, want := range map[string]string{
		"X-Frame-Options": "SAMEORIGIN", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "private, no-store",
		"Content-Type": "text/html; charset=utf-8",
	} {
		if got := doc.Header().Get(header); got != want {
			t.Errorf("%s: %q, want %q", header, got, want)
		}
	}
}

func TestPicturesThatAreNotPicturesOrAreNotThereAreCountedAsMissing(t *testing.T) {
	// a file that is called a picture and is a script of the kind that an SVG can carry
	dir, uids := pictureFolder(t, []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`))
	r := mailWithLayout(uids[0])
	r.htmls[9] = model.MessageHTML{
		HTML: `<p>one <img src="cid:logo@x"> two <img src="cid:nothing@x"> three <img src="cid:unknown@x"></p>`,
		Inline: []model.InlineRef{
			{ContentID: "logo@x", UID: uids[0], Size: 60},
			{ContentID: "nothing@x", UID: strings.Repeat("a", 32) + ".png", Size: 10}, // not on this disk
		},
	}
	h := newLocal(t, r, withFiles(dir))
	doc := get(t, h, local, "/api/message/9/html").Body.String()
	if strings.Contains(doc, "data:") || strings.Contains(doc, "<svg") || strings.Contains(doc, "onload") {
		t.Errorf("nothing of it is shown as a picture:\n%s", doc)
	}
	if !strings.Contains(doc, "3 picture(s) of this mail are not available.") {
		t.Errorf("the page counts them:\n%s", doc)
	}
}

func TestWithoutAnAttachmentFolderTheTextIsThereAndThePicturesAreNot(t *testing.T) {
	r := mailWithLayout(strings.Repeat("b", 32) + ".png")
	h := newLocal(t, r) // no Files
	rec := get(t, h, local, "/api/message/9/html")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Hello") || strings.Contains(rec.Body.String(), "data:") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestLargePicturesAreLeftOutAndTheTotalIsLimited(t *testing.T) {
	big := append(append([]byte{}, png1x1...), make([]byte, maxPictureBytes)...) // a picture followed by too much
	dir, uids := pictureFolder(t, big, png1x1)
	r := mailWithLayout(uids[0])
	r.htmls[9] = model.MessageHTML{
		HTML:   `<img src="cid:big@x"><img src="cid:small@x">`,
		Inline: []model.InlineRef{{ContentID: "big@x", UID: uids[0], Size: int64(len(big))}, {ContentID: "small@x", UID: uids[1], Size: int64(len(png1x1))}},
	}
	doc := get(t, newLocal(t, r, withFiles(dir)), local, "/api/message/9/html").Body.String()
	if strings.Count(doc, "data:image/png") != 1 || !strings.Contains(doc, "1 picture(s) of this mail are not available.") {
		t.Errorf("only the small one is shown:\n%s", doc[:min(len(doc), 1500)])
	}
}

func TestAMessageWithoutALayoutHasNoDocument(t *testing.T) {
	r := &fakeReader{msgs: map[int64]model.Message{9: msg9()}}
	h := newLocal(t, r)
	var m messageDTO
	if err := json.Unmarshal(get(t, h, local, "/api/message/9").Body.Bytes(), &m); err != nil || m.HTMLURL != "" {
		t.Errorf("no layout, no address of it: %q %v", m.HTMLURL, err)
	}
	rec := get(t, h, local, "/api/message/9/html")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "no layout") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Security-Policy"); !strings.Contains(got, "sandbox") {
		t.Errorf("even an error is a document that cannot run anything: %q", got)
	}
	for target, want := range map[string]int{"/api/message/0/html": 400, "/api/message/abc/html": 400, "/api/message/77/html": 404} {
		if rec := get(t, h, local, target); rec.Code != want {
			t.Errorf("%s: %d, want %d", target, rec.Code, want)
		}
	}
	r.msgErr = errors.New("the database is down")
	if rec := get(t, h, local, "/api/message/9/html"); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "database") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestTheNoticeIsInTheLanguageOfThePerson(t *testing.T) {
	dir, uids := pictureFolder(t, png1x1)
	h := newLocal(t, mailWithLayout(uids[0]), withFiles(dir))
	req := httpGet(t, "/api/message/9/html")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	rec := serve(h, req)
	if !strings.Contains(rec.Body.String(), "来自其他网站的图片没有加载。") {
		t.Errorf("%s", rec.Body)
	}
}

// ---- who may have the document ----

func TestTheDocumentOfAMessageFollowsTheRulesOfTheMessage(t *testing.T) {
	dir, uids := pictureFolder(t, png1x1)
	r := inbox()
	r.htmls = map[int64]model.MessageHTML{
		9:  {HTML: "<p>for una</p>", Inline: []model.InlineRef{{ContentID: "a@x", UID: uids[0], Size: 5}}},
		10: {HTML: "<p>PRIVATE-LAYOUT not for una</p>"},
	}
	e := newEnv(t, r, withFiles(dir))
	una, owner := e.session(eeUna), e.session(eeOwner)

	if rec := e.get(base+"/api/message/9/html", una); rec.Code != 200 || !strings.Contains(rec.Body.String(), "for una") {
		t.Errorf("a message they are part of: %d %s", rec.Code, rec.Body)
	}
	other, none := e.get(base+"/api/message/10/html", una), e.get(base+"/api/message/99/html", una)
	if other.Code != http.StatusNotFound || other.Body.String() != none.Body.String() || strings.Contains(other.Body.String(), "PRIVATE") {
		t.Errorf("a message that is not theirs looks like one that does not exist: %d %q / %d %q", other.Code, other.Body, none.Code, none.Body)
	}
	if rec := e.get(base+"/api/message/10/html", owner); rec.Code != 200 || !strings.Contains(rec.Body.String(), "PRIVATE-LAYOUT") {
		t.Errorf("the owner gets every document: %d %s", rec.Code, rec.Body)
	}
	if got := r.htmlScopes[0]; got.All || len(got.Addrs) != 1 || got.Addrs[0] != "una@example.com" {
		t.Errorf("the question is about the mail of the person: %+v", got)
	}
	if !r.htmlScopes[len(r.htmlScopes)-1].All {
		t.Errorf("and about all mail for the owner: %+v", r.htmlScopes)
	}
	// a deactivated account has no session that works
	if rec := e.get(base+"/api/message/9/html", e.session(eeGone)); rec.Code == 200 {
		t.Errorf("a deactivated account: %d", rec.Code)
	}
}

// ---- the people of a message ----

type fakePeople struct {
	mu    sync.Mutex
	byAdr map[string]string
	asked [][]string
	err   error
}

func (f *fakePeople) EEsByEmail(_ context.Context, emails []string) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, append([]string(nil), emails...))
	if f.err != nil {
		return nil, f.err
	}
	out := map[string]string{}
	for _, e := range emails {
		if ee, ok := f.byAdr[e]; ok {
			out[e] = ee
		}
	}
	return out, nil
}

func withPeopleOf(p People) func(*Options) { return func(o *Options) { o.People = p } }

func TestTheSendersOfTheHitsAndThePeopleOfAMessageCarryTheirPhotoCodes(t *testing.T) {
	r := inbox()
	r.searchRes = model.SearchResult{Hits: []model.Hit{
		{ID: 9, Subject: "Hello", SenderName: "Jane", SenderEmail: "Jane@Example.com", ReceivedAt: day()},
		{ID: 10, Subject: "Again", SenderName: "Jane", SenderEmail: "jane@example.com", ReceivedAt: day()},
		{ID: 11, Subject: "Stranger", SenderName: "Zed", SenderEmail: "zed@elsewhere.example", ReceivedAt: day()},
		{ID: 12, Subject: "No address", SenderName: "Nobody", SenderEmail: "", ReceivedAt: day()},
	}}
	people := &fakePeople{byAdr: map[string]string{"jane@example.com": "JA11A11", "una@example.com": "UN02B02", "ben@example.com": "BE33C33"}}
	e := newEnv(t, r, withPeopleOf(people))
	owner := e.session(eeOwner)

	var out searchResponse
	decode(t, e.get(base+"/api/search?q=hello", owner), &out)
	if len(out.Hits) != 4 || out.Hits[0].SenderEE != "JA11A11" || out.Hits[1].SenderEE != "JA11A11" || out.Hits[2].SenderEE != "" || out.Hits[3].SenderEE != "" {
		t.Errorf("%+v", out.Hits)
	}
	if len(people.asked) != 1 || len(people.asked[0]) != 2 {
		t.Errorf("one question for the whole page, each valid address once: %v", people.asked)
	}

	var m messageDTO
	decode(t, e.get(base+"/api/message/9", owner), &m)
	if m.Sender.Name != "Jane" || m.Sender.Email != "jane@example.com" || m.Sender.EE != "JA11A11" {
		t.Errorf("the sender: %+v", m.Sender)
	}
	if len(m.ToList) != 1 || m.ToList[0].Name != "Una" || m.ToList[0].Email != "una@example.com" || m.ToList[0].EE != "UN02B02" {
		t.Errorf("To: %+v", m.ToList)
	}
	if len(m.BccList) != 1 || m.BccList[0].Name != "Cleo" || m.BccList[0].EE != "" {
		t.Errorf("the owner sees the Bcc list, and Cleo has no account: %+v", m.BccList)
	}
	if m.To != "Me" || m.Cc != "Ben" || m.Bcc != "Cleo" {
		t.Errorf("the text fields stay as they were: %q %q %q", m.To, m.Cc, m.Bcc)
	}
}

func TestWithoutPhotosOrWhenTheLookupFailsThePageStillWorks(t *testing.T) {
	r := inbox()
	r.searchRes = model.SearchResult{Hits: []model.Hit{{ID: 9, Subject: "Hello", SenderEmail: "jane@example.com", ReceivedAt: day()}}}
	people := &fakePeople{byAdr: map[string]string{"jane@example.com": "JA11A11"}}

	// no address for photos: nobody is asked
	e := newEnv(t, r, withPeopleOf(people), func(o *Options) { o.PhotoURLTemplate = "" })
	var out searchResponse
	decode(t, e.get(base+"/api/search?q=hello", e.session(eeOwner)), &out)
	if len(out.Hits) != 1 || out.Hits[0].SenderEE != "" || len(people.asked) != 0 {
		t.Errorf("%+v asked=%v", out.Hits, people.asked)
	}

	// the lookup fails: the search and the message are fine, and the log says so without an address
	people.err = errors.New("connection refused")
	e = newEnv(t, r, withPeopleOf(people))
	owner := e.session(eeOwner)
	rec := e.get(base+"/api/search?q=hello", owner)
	decode(t, rec, &out)
	if rec.Code != 200 || len(out.Hits) != 1 || out.Hits[0].SenderEE != "" || out.Hits[0].SenderEmail != "jane@example.com" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if rec := e.get(base+"/api/message/9", owner); rec.Code != 200 {
		t.Errorf("%d", rec.Code)
	}
	if logged := e.log.String(); !strings.Contains(logged, "photos are not shown") || strings.Contains(logged, "jane@example.com") {
		t.Errorf("%s", logged)
	}
}

// Whoever else was in the Bcc list stays unknown to a person; the owner sees everybody.
func TestTheBccListInThePeopleOfAMessageFollowsTheRuleOfTheBccText(t *testing.T) {
	r := inbox() // message 11: To Ben, Bcc Una and Dan
	e := newEnv(t, r, withPeopleOf(&fakePeople{byAdr: map[string]string{"dan@example.com": "DA44D44"}}))
	una, owner := e.session(eeUna), e.session(eeOwner)

	var m messageDTO
	rec := e.get(base+"/api/message/11", una)
	decode(t, rec, &m)
	if len(m.BccList) != 1 || m.BccList[0].Email != "UNA@example.com" || m.Bcc != "Una@Example.com" {
		t.Errorf("a person who was in the list sees themselves only: %+v / %q", m.BccList, m.Bcc)
	}
	for _, leak := range []string{"dan@example.com", "Dan", "DA44D44"} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Errorf("the answer for the person holds %q: %s", leak, rec.Body)
		}
	}
	if len(m.ToList) != 1 || m.ToList[0].Name != "Ben" {
		t.Errorf("To is known to everybody who can see the message: %+v", m.ToList)
	}

	rec = e.get(base+"/api/message/11", owner)
	decode(t, rec, &m)
	if len(m.BccList) != 2 || m.BccList[1].Name != "Dan" || m.BccList[1].EE != "DA44D44" {
		t.Errorf("the owner sees the whole list: %+v", m.BccList)
	}

	// a person who is only in To or Cc of a message sees no Bcc entry at all
	rec = e.get(base+"/api/message/9", una)
	decode(t, rec, &m)
	if len(m.BccList) != 0 || strings.Contains(rec.Body.String(), "cleo@example.com") || strings.Contains(rec.Body.String(), "Cleo") {
		t.Errorf("%s", rec.Body)
	}
}

// A message whose recipients were not read with their addresses yet shows the names the index has.
func TestMessagesWithoutReadRecipientsShowTheNamesOnly(t *testing.T) {
	r := inbox()
	m := r.msgs[9]
	m.RecipientList = []model.Recipient{} // the people of the message are known, the list to show is not read yet
	m.ToNames, m.CcNames, m.BccNames = "Una; Ben Roe", "Cy", "Cleo"
	r.msgs[9] = m
	e := newEnv(t, r)

	var out messageDTO
	decode(t, e.get(base+"/api/message/9", e.session(eeOwner)), &out)
	if len(out.ToList) != 2 || out.ToList[1].Name != "Ben Roe" || out.ToList[1].Email != "" || len(out.CcList) != 1 || len(out.BccList) != 1 || out.BccList[0].Name != "Cleo" {
		t.Errorf("%+v", out)
	}
	rec := e.get(base+"/api/message/9", e.session(eeUna))
	decode(t, rec, &out)
	if len(out.BccList) != 0 || strings.Contains(rec.Body.String(), "Cleo") {
		t.Errorf("a person gets no names of the Bcc list: %s", rec.Body)
	}
}

// ---- unread ----

func TestOnlyTheOwnerKnowsWhatIsUnreadOrAsksForIt(t *testing.T) {
	r := inbox()
	m := r.msgs[9]
	m.Unread = true
	r.msgs[9] = m
	r.searchRes = model.SearchResult{Hits: []model.Hit{{ID: 9, Subject: "Hello", Unread: true, ReceivedAt: day()}}}
	e := newEnv(t, r)
	owner, una := e.session(eeOwner), e.session(eeUna)

	e.get(base+"/api/search?unread=1", owner)
	e.get(base+"/api/search?unread=1", una)
	e.get(base+"/api/search?unread=0", owner)
	e.get(base+"/api/search", owner)
	got := []bool{r.searchCalls[0].Unread, r.searchCalls[1].Unread, r.searchCalls[2].Unread, r.searchCalls[3].Unread}
	if got[0] != true || got[1] != false || got[2] != false || got[3] != false {
		t.Errorf("only the owner can ask for unread mail, and anybody else's request is not looked at: %v", got)
	}

	var out searchResponse
	decode(t, e.get(base+"/api/search", owner), &out)
	if len(out.Hits) != 1 || !out.Hits[0].Unread {
		t.Errorf("the owner is told: %+v", out.Hits)
	}
	rec := e.get(base+"/api/search", una)
	if strings.Contains(rec.Body.String(), "unread") {
		t.Errorf("a person learns nothing of the read state: %s", rec.Body)
	}
	var msg messageDTO
	decode(t, e.get(base+"/api/message/9", owner), &msg)
	if !msg.Unread {
		t.Error("the owner sees that the message is unread")
	}
	rec = e.get(base+"/api/message/9", una)
	if strings.Contains(rec.Body.String(), "unread") {
		t.Errorf("a person learns nothing of the read state: %s", rec.Body)
	}
}

func TestTheStatusOfTheOwnerCountsTheMessagesWithoutALayout(t *testing.T) {
	r := inbox()
	r.status.ContentPending = 123
	e := newEnv(t, r)
	var st statusDTO
	decode(t, e.get(base+"/api/status", e.session(eeOwner)), &st)
	if st.ContentPending != 123 {
		t.Errorf("%+v", st)
	}
	rec := e.get(base+"/api/status", e.session(eeUna))
	if strings.Contains(rec.Body.String(), "content_pending") {
		t.Errorf("%s", rec.Body)
	}
}

func day() time.Time { return time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC) }

// httpGet builds a request for the page of this computer; serve sends it.
func httpGet(t *testing.T, target string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = local
	return req
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}
