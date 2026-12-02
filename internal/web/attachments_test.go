package web

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"maillens/internal/attach"
	"maillens/internal/model"
)

// attachmentFolder makes an attachment folder with one stored file and returns it with the name of the file.
func attachmentFolder(t *testing.T, content string) (*attach.Dir, string) {
	t.Helper()
	dir, err := attach.Open(filepath.Join(t.TempDir(), "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	tmp, _ := dir.TempPath()
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := dir.Commit(tmp, "pdf")
	if err != nil {
		t.Fatal(err)
	}
	return dir, st.UID
}

// withFiles gives the page an attachment folder.
func withFiles(f AttachmentOpener) func(*Options) { return func(o *Options) { o.Files = f } }

func TestTheMessageListsItsAttachmentsAndOffersTheFilesThatAreThere(t *testing.T) {
	dir, uid := attachmentFolder(t, "%PDF content")
	m := msg9()
	m.AttachmentNames = "Report.pdf; setup.exe; gone.pdf"
	r := &fakeReader{msgs: map[int64]model.Message{9: m}, atts: map[int64][]model.AttachmentRef{9: {
		{Position: 1, FileName: "Report.pdf", Size: 12, UID: uid, State: model.AttSaved},
		{Position: 2, FileName: "setup.exe", Size: 99, State: model.AttSkippedType},
		{Position: 3, FileName: "gone.pdf", Size: 5, UID: strings.Repeat("a", 32) + ".pdf", State: model.AttSaved}, // not on this disk
	}}}
	h := newLocal(t, r, withFiles(dir))
	var out messageDTO
	if err := json.Unmarshal(get(t, h, local, "/api/message/9").Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.AttachmentFiles) != 3 {
		t.Fatalf("%+v", out.AttachmentFiles)
	}
	if a := out.AttachmentFiles[0]; a.URL != "/attachment/9/1" || a.Name != "Report.pdf" || a.State != "saved" || a.SizeBytes != 12 {
		t.Errorf("a saved file that is here can be downloaded: %+v", a)
	}
	if a := out.AttachmentFiles[1]; a.URL != "" || a.State != "skipped_type" {
		t.Errorf("a skipped attachment has no link: %+v", a)
	}
	if a := out.AttachmentFiles[2]; a.URL != "" || a.State != "saved" {
		t.Errorf("a file that is not in the folder of this machine has no link either: %+v", a)
	}

	r.attsErr = errors.New("database hiccup")
	if rec := get(t, h, local, "/api/message/9"); rec.Code != 200 {
		t.Errorf("a failure to read the attachments does not fail the message: %d", rec.Code)
	}

	r.attsErr = nil
	plain := msg9()
	plain.HasAttachments = false
	r.msgs[9] = plain
	out = messageDTO{}
	_ = json.Unmarshal(get(t, h, local, "/api/message/9").Body.Bytes(), &out)
	if out.AttachmentFiles == nil || len(out.AttachmentFiles) != 0 {
		t.Errorf("a message without attachments has an empty list, not null: %+v", out.AttachmentFiles)
	}
}

func TestTheAddressOfAFileCarriesTheBasePath(t *testing.T) {
	dir, uid := attachmentFolder(t, "x")
	r := &fakeReader{msgs: map[int64]model.Message{9: msg9()}, atts: map[int64][]model.AttachmentRef{9: {{Position: 1, FileName: "a.pdf", UID: uid, State: model.AttSaved}}}}
	h := newLocal(t, r, withFiles(dir), func(o *Options) { o.BasePath = "/maillens/" })
	var out messageDTO
	_ = json.Unmarshal(get(t, h, local, "/maillens/api/message/9").Body.Bytes(), &out)
	if len(out.AttachmentFiles) != 1 || out.AttachmentFiles[0].URL != "/maillens/attachment/9/1" {
		t.Errorf("%+v", out.AttachmentFiles)
	}
	if rec := get(t, h, local, out.AttachmentFiles[0].URL); rec.Code != 200 {
		t.Errorf("the address works: %d", rec.Code)
	}
}

func TestAnAttachmentIsOnlyEverSentAsADownload(t *testing.T) {
	dir, uid := attachmentFolder(t, "%PDF the content")
	r := &fakeReader{msgs: map[int64]model.Message{7: msg9()}, atts: map[int64][]model.AttachmentRef{7: {
		{Position: 1, FileName: "Quarterly report: Q3/Q4 \"final\".pdf", Size: 16, UID: uid, State: model.AttSaved},
		{Position: 2, FileName: "報告書.pdf", Size: 16, UID: uid, State: model.AttSaved},
		{Position: 3, FileName: "../../evil\r\nX-Injected: 1.html", Size: 16, UID: uid, State: model.AttSaved},
	}}}
	h := newLocal(t, r, withFiles(dir))
	rec := get(t, h, local, "/attachment/7/1")
	if rec.Code != 200 || rec.Body.String() != "%PDF the content" {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("the browser must not render it: %q", ct)
	}
	cd := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment") {
		t.Errorf("Content-Disposition %q", cd)
	}
	if _, params, err := mime.ParseMediaType(cd); err != nil || params["filename"] != `Quarterly report_ Q3_Q4 _final_.pdf` {
		t.Errorf("the name is made safe for a header: %q %v", cd, err)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("the security headers apply to downloads as well")
	}

	if _, params, err := mime.ParseMediaType(get(t, h, local, "/attachment/7/2").Header().Get("Content-Disposition")); err != nil || params["filename"] != "報告書.pdf" {
		t.Errorf("a name in another script survives: %v %v", params, err)
	}
	evil := get(t, h, local, "/attachment/7/3")
	if strings.ContainsAny(evil.Header().Get("Content-Disposition"), "\r\n") || evil.Header().Get("X-Injected") != "" {
		t.Errorf("a header cannot be injected through a file name: %q", evil.Header())
	}
	if _, params, _ := mime.ParseMediaType(evil.Header().Get("Content-Disposition")); strings.ContainsAny(params["filename"], `/\`) {
		t.Errorf("no path in the name: %q", params["filename"])
	}
}

func TestAnAttachmentThatCannotBeSentSaysWhy(t *testing.T) {
	dir, uid := attachmentFolder(t, "x")
	r := &fakeReader{msgs: map[int64]model.Message{7: msg9()}, atts: map[int64][]model.AttachmentRef{7: {
		{Position: 1, FileName: "a.pdf", UID: uid, State: model.AttSaved},
		{Position: 2, FileName: "b.exe", State: model.AttSkippedType},
		{Position: 3, FileName: "c.pdf", UID: strings.Repeat("b", 32) + ".pdf", State: model.AttSaved},
	}}}
	h := newLocal(t, r, withFiles(dir))
	cases := map[string]int{
		"/attachment/7/1":   200,
		"/attachment/7/2":   404, // not saved
		"/attachment/7/3":   404, // not on this disk
		"/attachment/7/9":   404, // no such attachment
		"/attachment/8/1":   404, // no such message
		"/attachment/abc/1": 400,
		"/attachment/0/1":   400,
		"/attachment/7/0":   400,
		"/attachment/7/x":   400,
	}
	for target, want := range cases {
		if rec := get(t, h, local, target); rec.Code != want {
			t.Errorf("%s: %d, want %d (%s)", target, rec.Code, want, rec.Body)
		}
	}
	if rec := get(t, h, "evil.example", "/attachment/7/1"); rec.Code != http.StatusForbidden {
		t.Errorf("a request for another host name is refused: %d", rec.Code)
	}

	// a page without an attachment folder cannot hand anything out
	if rec := get(t, newLocal(t, r), local, "/attachment/7/1"); rec.Code != http.StatusNotFound {
		t.Errorf("no attachments.dir: %d", rec.Code)
	}
	r.attsErr = errors.New(`pq: password authentication failed for user "mailuser42"`)
	if rec := get(t, h, local, "/attachment/7/1"); rec.Code != 500 || strings.Contains(rec.Body.String(), "mailuser42") {
		t.Errorf("an error is reported without its details: %d %s", rec.Code, rec.Body)
	}
}

func TestOnlyReadingIsAllowedForAttachmentsToo(t *testing.T) {
	dir, _ := attachmentFolder(t, "x")
	h := newLocal(t, &fakeReader{}, withFiles(dir))
	post := httptest.NewRequest(http.MethodPost, "/attachment/1/1", nil)
	post.Host = local
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, post)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST gave %d", rec.Code)
	}
}

func TestTheStatusSaysWhatTheBackgroundSyncIsDoing(t *testing.T) {
	r := &fakeReader{status: model.Status{Messages: 5, Attachments: 3, AttachmentBytes: 1234, AttachmentsPending: 2, Mailbox: "mailbox:me"}}
	act := model.SyncActivity{Enabled: true, State: "waiting for Outlook", Detail: "cannot connect", Since: time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)}
	h := newLocal(t, r, func(o *Options) { o.Activity = func() model.SyncActivity { return act } })
	var st statusDTO
	_ = json.Unmarshal(get(t, h, local, "/api/status").Body.Bytes(), &st)
	if st.Sync == nil || !st.Sync.Enabled || st.Sync.State != "waiting for Outlook" || st.Sync.Detail != "cannot connect" || st.Sync.Since != "2026-12-02T08:00:00Z" {
		t.Errorf("sync: %+v", st.Sync)
	}
	if st.Attachments == nil || st.Attachments.Files != 3 || st.Attachments.Bytes != 1234 || st.Attachments.Pending != 2 || st.Attachments.Download || st.Mailbox != "mailbox:me" {
		t.Errorf("attachments: %+v mailbox %q", st.Attachments, st.Mailbox)
	}

	act.State = "idle" // the activity is live, the rest of the status is cached
	_ = json.Unmarshal(get(t, h, local, "/api/status").Body.Bytes(), &st)
	if st.Sync.State != "idle" || r.statusCalls != 1 {
		t.Errorf("the sync state is not cached: %q, status asked %d times", st.Sync.State, r.statusCalls)
	}

	var plain statusDTO
	_ = json.Unmarshal(get(t, newLocal(t, &fakeReader{}), local, "/api/status").Body.Bytes(), &plain)
	if plain.Sync != nil {
		t.Errorf("a page that does not know a sync says nothing: %+v", plain.Sync)
	}
}
