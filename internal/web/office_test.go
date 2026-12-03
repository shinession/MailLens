package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"maillens/internal/accounts"
	"maillens/internal/attach"
	"maillens/internal/auth"
	"maillens/internal/model"
)

// folderWith makes an attachment folder with a file for every name in files (the content is the value), and returns it with
// the stored name of each file by the key.
func folderWith(t *testing.T, files map[string]string) (*attach.Dir, map[string]string) {
	t.Helper()
	dir, err := attach.Open(filepath.Join(t.TempDir(), "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	uids := map[string]string{}
	for ext, content := range files {
		tmp, _ := dir.TempPath()
		if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		st, err := dir.Commit(tmp, ext)
		if err != nil {
			t.Fatal(err)
		}
		uids[ext] = st.UID
	}
	return dir, uids
}

const (
	xlsxBody = "PK-xlsx-content-0123456789"
	pdfBody  = "%PDF-1.7 the content of the pdf"
)

// officeMail is a message with an Excel file, a Word file, a PDF, a ZIP, a file that is not on this disk and one that is
// named like a PDF and is not one.
func officeMail(t *testing.T) (*fakeReader, *attach.Dir) {
	t.Helper()
	dir, uid := folderWith(t, map[string]string{"xlsx": xlsxBody, "docx": "PK-docx", "pdf": pdfBody, "zip": "PK-zip", "html": "<script>alert(1)</script>"})
	m := msg9()
	r := &fakeReader{msgs: map[int64]model.Message{9: m}, atts: map[int64][]model.AttachmentRef{9: {
		{Position: 1, FileName: "Budget 2027.xlsx", Size: 26, UID: uid["xlsx"], State: model.AttSaved},
		{Position: 2, FileName: "Plan.DOCX", Size: 7, UID: uid["docx"], State: model.AttSaved},
		{Position: 3, FileName: "Offer.pdf", Size: 31, UID: uid["pdf"], State: model.AttSaved},
		{Position: 4, FileName: "data.zip", Size: 6, UID: uid["zip"], State: model.AttSaved},
		{Position: 5, FileName: "gone.xlsx", Size: 6, UID: strings.Repeat("a", 32) + ".xlsx", State: model.AttSaved},
		{Position: 6, FileName: "fake.pdf", Size: 25, UID: uid["html"], State: model.AttSaved},
		{Position: 7, FileName: "skipped.xlsx", Size: 6, State: model.AttSkippedSize},
		{Position: 8, FileName: "Slides.pptx", Size: 7, UID: uid["docx"], State: model.AttSaved},
		{Position: 9, FileName: "report.csv", Size: 7, UID: uid["docx"], State: model.AttSaved},
	}}}
	return r, dir
}

func defaultOffice() OfficeOptions {
	return OfficeOptions{
		Enabled: true, Mode: "ofv",
		Excel: []string{"xlsx", "xls", "csv"}, Word: []string{"doc", "docx"}, PowerPoint: []string{"ppt", "pptx"},
	}
}

func withOffice(o OfficeOptions) func(*Options) { return func(opt *Options) { opt.Office = o } }

// asScript sends a request with the header that the script of the page adds to its own requests.
func (e *env) asScript(method, target, sid string) *httptest.ResponseRecorder {
	return e.do(method, target, sid, "X-Requested-With", auth.RequestedWith)
}

func TestTheAttachmentsSayWhatAClickOnThemDoes(t *testing.T) {
	r, dir := officeMail(t)
	e := newEnv(t, r, withFiles(dir), withOffice(defaultOffice()))
	var m messageDTO
	decode(t, e.get(base+"/api/message/9", e.session(eeOwner)), &m)
	got := map[string][2]string{}
	for _, a := range m.AttachmentFiles {
		got[a.Name] = [2]string{a.Open, a.OpenURL}
	}
	for name, want := range map[string][2]string{
		"Budget 2027.xlsx": {"excel", base + "/api/message/9/attachment/1/office"},
		"Plan.DOCX":        {"word", base + "/api/message/9/attachment/2/office"},
		"Slides.pptx":      {"powerpoint", base + "/api/message/9/attachment/8/office"},
		"report.csv":       {"excel", base + "/api/message/9/attachment/9/office"},
		"Offer.pdf":        {"pdf", base + "/attachment/9/3?inline=1"},
		"fake.pdf":         {"pdf", base + "/attachment/9/6?inline=1"}, // the server decides again, by what the file is, when it is asked
		"data.zip":         {"", ""},
		"gone.xlsx":        {"", ""}, // a file that is not on this disk cannot be opened
		"skipped.xlsx":     {"", ""},
	} {
		if got[name] != want {
			t.Errorf("%s: %v, want %v", name, got[name], want)
		}
	}
	// an owner and a person get the same; what a person may open is decided by the message
	if strings.Contains(e.get(base+"/api/message/9", e.session(eeOwner)).Body.String(), "ms-excel") {
		t.Error("the address scheme comes with the link, not with the message")
	}
}

func TestOfficeIsOffOrOnAsConfigured(t *testing.T) {
	r, dir := officeMail(t)
	for name, o := range map[string]OfficeOptions{
		"switched off":        {Enabled: false, Mode: "ofv", Excel: []string{"xlsx"}},
		"no types":            {Enabled: true, Mode: "ofv"},
		"the zero value":      {},
		"only Word is wanted": {Enabled: true, Mode: "ofv", Word: []string{".DOCX"}},
	} {
		e := newEnv(t, r, withFiles(dir), withOffice(o))
		var m messageDTO
		decode(t, e.get(base+"/api/message/9", e.session(eeOwner)), &m)
		for _, a := range m.AttachmentFiles {
			want := ""
			switch {
			case a.Name == "Offer.pdf" || a.Name == "fake.pdf":
				want = "pdf" // not an Office file: the browser shows it, whatever is set for Office
			case name == "only Word is wanted" && a.Name == "Plan.DOCX":
				want = "word" // the dot and the case of a type do not matter
			}
			if a.Open != want {
				t.Errorf("%s: %s opens as %q, want %q", name, a.Name, a.Open, want)
			}
		}
		if rec := e.asScript("POST", base+"/api/message/9/attachment/1/office", e.session(eeOwner)); name != "only Word is wanted" && rec.Code != 404 && rec.Code != 400 {
			t.Errorf("%s: a link is made although Office is off: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestALinkOpensOneAttachmentInOffice(t *testing.T) {
	r, dir := officeMail(t)
	clock := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	e := newEnv(t, r, withFiles(dir), withOffice(defaultOffice()), func(o *Options) { o.Now = func() time.Time { return clock } })
	sid := e.session(eeOwner)

	rec := e.asScript("POST", base+"/api/message/9/attachment/1/office", sid)
	var link officeLinkDTO
	decode(t, rec, &link)
	if rec.Code != 200 || link.Launch != "ms-excel:ofv|u|" || link.Program != "excel" || link.ExpiresIn != 600 {
		t.Fatalf("%d %+v", rec.Code, link)
	}
	if !strings.HasPrefix(link.Path, base+"/office/") || !strings.HasSuffix(link.Path, "/Budget%202027.xlsx") {
		t.Errorf("the address ends with the name of the file, which is how Office knows what it is: %s", link.Path)
	}

	// Office has no session, and gets the file
	file := e.get(link.Path, "")
	if file.Code != 200 || file.Body.String() != xlsxBody {
		t.Fatalf("%d %q", file.Code, file.Body)
	}
	h := file.Header()
	if h.Get("Content-Type") != "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Cache-Control") != "private, no-store" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("headers: %v", h)
	}
	if h.Get("Content-Disposition") != "" {
		t.Errorf("a file for Office has no disposition, as with the Dash application: %q", h.Get("Content-Disposition"))
	}
	// Office asks for the head of the file and for pieces of it
	if head := e.do("HEAD", link.Path, ""); head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != "26" {
		t.Errorf("HEAD: %d %v", head.Code, head.Header())
	}
	if part := e.get(link.Path, "", "Range", "bytes=3-6"); part.Code != 206 || part.Body.String() != xlsxBody[3:7] {
		t.Errorf("a range: %d %q", part.Code, part.Body)
	}
	// the name in the address does not decide anything: the token does
	if other := e.get(base+"/office/"+strings.Split(link.Path, "/")[len(strings.Split(link.Path, "/"))-2]+"/whatever.xlsx", ""); other.Code != 200 || other.Body.String() != xlsxBody {
		t.Errorf("the token alone: %d", other.Code)
	}

	// the link ends after ten minutes
	clock = clock.Add(9*time.Minute + 59*time.Second)
	if rec := e.get(link.Path, ""); rec.Code != 200 {
		t.Errorf("a link is good for ten minutes: %d", rec.Code)
	}
	clock = clock.Add(2 * time.Second)
	if rec := e.get(link.Path, ""); rec.Code != 404 || strings.Contains(rec.Body.String(), "xlsx") {
		t.Errorf("and not longer: %d %s", rec.Code, rec.Body)
	}
}

func TestTheModeAndTheProgramComeFromTheSettings(t *testing.T) {
	r, dir := officeMail(t)
	o := defaultOffice()
	o.Mode = "ofe"
	e := newEnv(t, r, withFiles(dir), withOffice(o))
	sid := e.session(eeOwner)
	for pos, want := range map[int]string{1: "ms-excel:ofe|u|", 2: "ms-word:ofe|u|", 8: "ms-powerpoint:ofe|u|", 9: "ms-excel:ofe|u|"} {
		var link officeLinkDTO
		decode(t, e.asScript("POST", base+"/api/message/9/attachment/"+string(rune('0'+pos))+"/office", sid), &link)
		if link.Launch != want {
			t.Errorf("attachment %d: %q, want %q", pos, link.Launch, want)
		}
	}
	// anything but ofe is a view: reading is the safe one
	o.Mode = "something"
	e = newEnv(t, r, withFiles(dir), withOffice(o))
	var link officeLinkDTO
	decode(t, e.asScript("POST", base+"/api/message/9/attachment/1/office", e.session(eeOwner)), &link)
	if link.Launch != "ms-excel:ofv|u|" {
		t.Errorf("%q", link.Launch)
	}
}

func TestALinkIsOnlyMadeForWhatThePersonMayOpen(t *testing.T) {
	r, dir := officeMail(t)
	secret := msg9()
	secret.ID, secret.SenderEmail = 20, "ceo@example.com"
	secret.Recipients = []model.Recipient{{Kind: model.RcptTo, Name: "Cleo", Address: "cleo@example.com"}}
	secret.BccNames, secret.BccAddrs = "", nil
	r.msgs[20] = secret
	r.atts[20] = []model.AttachmentRef{{Position: 1, FileName: "Salaries.xlsx", UID: r.atts[9][0].UID, State: model.AttSaved}}
	// Una is a recipient of message 9
	m9 := r.msgs[9]
	m9.Recipients = []model.Recipient{{Kind: model.RcptTo, Name: "Una", Address: "una@example.com"}}
	m9.BccNames, m9.BccAddrs = "", nil
	r.msgs[9] = m9

	e := newEnv(t, r, withFiles(dir), withOffice(defaultOffice()))
	owner, una := e.session(eeOwner), e.session(eeUna)
	for name, c := range map[string]struct {
		rec  *httptest.ResponseRecorder
		code int
	}{
		"nobody signed in":                 {e.asScript("POST", base+"/api/message/9/attachment/1/office", ""), 401},
		"the owner":                        {e.asScript("POST", base+"/api/message/20/attachment/1/office", owner), 200},
		"a person, for their own mail":     {e.asScript("POST", base+"/api/message/9/attachment/1/office", una), 200},
		"a person, for the mail of others": {e.asScript("POST", base+"/api/message/20/attachment/1/office", una), 404},
		"without the header of the page":   {e.do("POST", base+"/api/message/9/attachment/1/office", una), 403},
		"from another site":                {e.do("POST", base+"/api/message/9/attachment/1/office", una, "X-Requested-With", auth.RequestedWith, "Origin", "http://evil.example"), 403},
		"a type that is not for Office":    {e.asScript("POST", base+"/api/message/9/attachment/4/office", una), 400},
		"a PDF":                            {e.asScript("POST", base+"/api/message/9/attachment/3/office", una), 400},
		"a file that is not on this disk":  {e.asScript("POST", base+"/api/message/9/attachment/5/office", una), 404},
		"an attachment that was skipped":   {e.asScript("POST", base+"/api/message/9/attachment/7/office", una), 404},
		"a place that does not exist":      {e.asScript("POST", base+"/api/message/9/attachment/99/office", una), 404},
		"a bad number":                     {e.asScript("POST", base+"/api/message/9/attachment/0/office", una), 400},
		"a GET of the address":             {e.asScript("GET", base+"/api/message/9/attachment/1/office", una), 405},
	} {
		if c.rec.Code != c.code {
			t.Errorf("%s: %d, want %d: %s", name, c.rec.Code, c.code, c.rec.Body)
		}
	}
}

// What the link was made for is checked again when it is used: the person is the one that it was made for, as they are now.
func TestALinkEndsWithTheAccountOfThePersonItWasMadeFor(t *testing.T) {
	r, dir := officeMail(t)
	m9 := r.msgs[9]
	m9.Recipients = []model.Recipient{{Kind: model.RcptTo, Name: "Una", Address: "una@example.com"}}
	m9.BccNames, m9.BccAddrs = "", nil
	r.msgs[9] = m9
	e := newEnv(t, r, withFiles(dir), withOffice(defaultOffice()))
	var link officeLinkDTO
	decode(t, e.asScript("POST", base+"/api/message/9/attachment/1/office", e.session(eeUna)), &link)
	if rec := e.get(link.Path, ""); rec.Code != 200 {
		t.Fatalf("%d", rec.Code)
	}
	// the mail is not theirs any more (their address changed)
	e.users.set(eeUna, func(a *accounts.Account) { a.Email = "una.new@example.com" })
	if rec := e.get(link.Path, ""); rec.Code != 404 {
		t.Errorf("a person who does not see the message any more: %d", rec.Code)
	}
	e.users.set(eeUna, func(a *accounts.Account) { a.Email = "una@example.com" })
	if rec := e.get(link.Path, ""); rec.Code != 200 {
		t.Errorf("and back: %d", rec.Code)
	}
	// the account is switched off
	e.users.set(eeUna, func(a *accounts.Account) { a.Activated = false })
	if rec := e.get(link.Path, ""); rec.Code != 404 {
		t.Errorf("an account that is switched off: %d", rec.Code)
	}
	if !strings.Contains(e.log.String(), "not active any more") {
		t.Errorf("the log says why: %s", e.log)
	}
}

func TestAnAddressThatIsNoLinkGetsNothing(t *testing.T) {
	r, dir := officeMail(t)
	e := newEnv(t, r, withFiles(dir), withOffice(defaultOffice()))
	for _, target := range []string{
		"/office/", "/office/x", "/office/x/y.xlsx", "/office/" + strings.Repeat("A", 43) + "/a.xlsx", "/office/" + strings.Repeat("A", 500) + "/a.xlsx",
		"/office/../attachment/9/1", "/office/%2e%2e/%2e%2e/api/status", "/office//a.xlsx",
	} {
		rec := e.get(base+target, "")
		if rec.Code == 200 || strings.Contains(rec.Body.String(), "Budget") || strings.Contains(rec.Body.String(), xlsxBody) {
			t.Errorf("%s: %d %q", target, rec.Code, rec.Body)
		}
	}
	// the download of the page still wants a session
	if rec := e.get(base+"/attachment/9/1", ""); rec.Code == 200 {
		t.Errorf("a download without a session: %d", rec.Code)
	}
}

func TestOnlyTheTypesOfOfficeAreSentFromALinkAndNeverAsSomethingABrowserShows(t *testing.T) {
	r, dir := officeMail(t)
	r.atts[9][3].FileName = "page.html" // somebody puts a type of a browser on the list of Office
	o := defaultOffice()
	o.Word = append(o.Word, "html", "xml")
	r.atts[9] = append(r.atts[9], model.AttachmentRef{Position: 10, FileName: "doc.xml", UID: r.atts[9][5].UID, State: model.AttSaved})
	e := newEnv(t, r, withFiles(dir), withOffice(o))
	sid := e.session(eeOwner)
	for _, pos := range []string{"4", "10"} {
		var link officeLinkDTO
		rec := e.asScript("POST", base+"/api/message/9/attachment/"+pos+"/office", sid)
		decode(t, rec, &link)
		file := e.get(link.Path, "")
		if rec.Code != 200 || file.Code != 200 {
			t.Fatalf("%s: %d %d", pos, rec.Code, file.Code)
		}
		if ct := file.Header().Get("Content-Type"); ct != "application/octet-stream" {
			t.Errorf("a type that Office has no type for is a stream, never what a browser shows: %q", ct)
		}
		if file.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(file.Header().Get("Content-Security-Policy"), "default-src 'none'") {
			t.Errorf("%v", file.Header())
		}
	}
}

func TestWithoutASignInALinkIsMadeForTheScriptOfThePageOnly(t *testing.T) {
	r, dir := officeMail(t)
	h := newLocal(t, r, withFiles(dir), withOffice(defaultOffice()))
	post := func(hdr ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/message/9/attachment/1/office", nil)
		req.Host = local
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post(); rec.Code != 403 {
		t.Errorf("a form of another site: %d", rec.Code)
	}
	if rec := post("X-Requested-With", auth.RequestedWith, "Origin", "http://evil.example"); rec.Code != 403 {
		t.Errorf("a script of another site: %d", rec.Code)
	}
	rec := post("X-Requested-With", auth.RequestedWith)
	var link officeLinkDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &link); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if file := get(t, h, local, link.Path); file.Code != 200 || file.Body.String() != xlsxBody {
		t.Errorf("%d", file.Code)
	}
}

func TestThereIsARoomForOnlyAManyLinks(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	l := officeLinks{now: func() time.Time { return now }}
	seen := map[string]bool{}
	for i := 0; i < maxOfficeLinks; i++ {
		tok, ok := l.issue(officeLink{messageID: int64(i + 1), position: 1})
		if !ok || len(tok) != 43 || seen[tok] {
			t.Fatalf("link %d: %q %v", i, tok, ok)
		}
		seen[tok] = true
	}
	if _, ok := l.issue(officeLink{messageID: 1, position: 1}); ok {
		t.Error("no more links while all of them are good")
	}
	now = now.Add(officeLinkTTL + time.Second)
	if _, ok := l.issue(officeLink{messageID: 1, position: 1}); !ok {
		t.Error("the links that ended make room")
	}
	if len(l.m) > 2 {
		t.Errorf("the links that ended are gone: %d", len(l.m))
	}
}

func TestAPdfIsShownByTheBrowserOnlyWhenItIsOneAndOnlyWhenAsked(t *testing.T) {
	r, dir := officeMail(t)
	e := newEnv(t, r, withFiles(dir), withOffice(defaultOffice()))
	sid := e.session(eeOwner)

	rec := e.get(base+"/attachment/9/3?inline=1", sid)
	if rec.Code != 200 || rec.Body.String() != pdfBody || rec.Header().Get("Content-Type") != "application/pdf" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "inline") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("a PDF for the viewer: %d %v", rec.Code, rec.Header())
	}
	// without the request of the page it is the download it always was
	rec = e.get(base+"/attachment/9/3", sid)
	if rec.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("%v", rec.Header())
	}
	// a file that is called a PDF and is not one is a download too, and so is anything else that is asked for inline
	for _, pos := range []string{"6", "1", "4"} {
		rec = e.get(base+"/attachment/9/"+pos+"?inline=1", sid)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
			t.Errorf("attachment %s: %d %v", pos, rec.Code, rec.Header())
		}
	}
	// the rules of access are those of the download
	if rec := e.get(base+"/attachment/9/3?inline=1", ""); rec.Code == 200 {
		t.Errorf("without a session: %d", rec.Code)
	}
	// and "%PDF-" after the first kilobyte is not a PDF header
	r.atts[9][2].FileName = "late.pdf"
	late, lateUID := folderWith(t, map[string]string{"pdf": strings.Repeat("x", 2000) + "%PDF-1.7"})
	e = newEnv(t, r, withFiles(late))
	r.atts[9][2].UID = lateUID["pdf"]
	if rec := e.get(base+"/attachment/9/3?inline=1", e.session(eeOwner)); rec.Header().Get("Content-Type") != "application/octet-stream" {
		t.Errorf("%v", rec.Header())
	}
}
