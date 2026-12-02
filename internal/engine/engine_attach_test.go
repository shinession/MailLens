package engine

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"maillens/internal/attach"
	"maillens/internal/model"
	"maillens/internal/source"
)

// withAttachments lets the world save attachments into a folder of its own.
func (w *world) withAttachments(t *testing.T) *attach.Dir {
	t.Helper()
	dir, err := attach.Open(filepath.Join(t.TempDir(), "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	w.attach = &Attachments{Files: dir, SkipTypes: map[string]bool{"exe": true, "js": true}}
	return dir
}

// addMail adds a mail with attachments: each is a name and its content.
func (w *world) addMail(folder, entry string, received int, atts ...fakeAtt) {
	w.add(folder, entry, "<"+entry+">", 1000, day(received), "text of "+entry)
	w.edit(folder, entry, func(m *model.Meta) { m.HasAttachments = true })
	for i := range atts {
		atts[i].Position = i + 1
	}
	w.src.atts[entry] = atts
}

func file(name, content string) fakeAtt {
	return fakeAtt{Attachment: source.Attachment{FileName: name, Size: int64(len(content))}, data: []byte(content)}
}

func md5hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// filesIn counts the files of the attachment folder, without the staging folder.
func filesIn(t *testing.T, dir *attach.Dir) (stored, staged int) {
	t.Helper()
	_ = filepath.WalkDir(dir.Root(), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if strings.Contains(p, string(filepath.Separator)+".tmp"+string(filepath.Separator)) {
				staged++
			} else {
				stored++
			}
		}
		return nil
	})
	return
}

func (w *world) refs(entry string) []model.AttachmentRow { return w.row(entry).atts }

func TestAnAttachmentIsKeptOnceHoweverManyMailsCarryIt(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("Report.PDF", "same bytes"), file("notes.txt", "only here"))
	w.addMail(`me\Inbox`, "m2", 2, file("copy of report.pdf", "same bytes"))
	r := w.mustRun(t, opts())

	if r.Attachments.Messages != 2 || r.Attachments.Saved != 2 || r.Attachments.Known != 1 || r.Attachments.Bytes != int64(len("same bytes")+len("only here")) {
		t.Errorf("%+v", r.Attachments)
	}
	want := md5hex("same bytes") + ".pdf"
	a, b := w.refs("m1"), w.refs("m2")
	if len(a) != 2 || a[0].UID != want || a[0].Type != "pdf" || a[0].MD5 != md5hex("same bytes") || a[0].State != model.AttSaved || a[0].FileName != "Report.PDF" {
		t.Errorf("the first mail: %+v", a)
	}
	if len(b) != 1 || b[0].UID != want {
		t.Errorf("the second mail refers to the same file: %+v", b)
	}
	if stored, staged := filesIn(t, dir); stored != 2 || staged != 0 {
		t.Errorf("two different files on the disk and nothing left in the staging folder: stored=%d staged=%d", stored, staged)
	}
	f, err := dir.File(want)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 100)
	if n, _ := f.Read(buf); string(buf[:n]) != "same bytes" {
		t.Errorf("content %q", buf[:n])
	}
}

func TestTheSameBytesWithAnotherTypeAreAnotherFile(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.csv", "1,2,3"), file("a.txt", "1,2,3"), file("noextension", "1,2,3"))
	w.mustRun(t, opts())
	rows := w.refs("m1")
	if len(rows) != 3 || rows[0].UID != md5hex("1,2,3")+".csv" || rows[1].UID != md5hex("1,2,3")+".txt" || rows[2].UID != md5hex("1,2,3")+".bin" {
		t.Errorf("uid is the MD5 and the type: %+v", rows)
	}
	if stored, _ := filesIn(t, dir); stored != 3 {
		t.Errorf("%d files", stored)
	}
}

func TestProgramsLargeFilesAndLinksAreNotSavedButRecorded(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.attach.MaxBytes = 10
	w.folder(`me\Inbox`)
	link := fakeAtt{Attachment: source.Attachment{FileName: "shared.docx", Kind: source.AttachLink}}
	w.addMail(`me\Inbox`, "m1", 1, file("setup.EXE", "MZ"), file("big.bin", "0123456789ABC"), link, file("ok.txt", "fine"))
	r := w.mustRun(t, opts())

	rows := w.refs("m1")
	if len(rows) != 4 {
		t.Fatalf("every attachment is recorded: %+v", rows)
	}
	got := []string{rows[0].State, rows[1].State, rows[2].State, rows[3].State}
	if strings.Join(got, ",") != "skipped_type,skipped_size,link,saved" {
		t.Errorf("states %v", got)
	}
	for _, i := range []int{0, 1, 2} {
		if rows[i].UID != "" || rows[i].FileName == "" {
			t.Errorf("a skipped attachment has no file but keeps its name: %+v", rows[i])
		}
	}
	if r.Attachments.Skipped != 3 || r.Attachments.Saved != 1 {
		t.Errorf("%+v", r.Attachments)
	}
	if stored, staged := filesIn(t, dir); stored != 1 || staged != 0 {
		t.Errorf("stored=%d staged=%d", stored, staged)
	}
}

func TestAMailInsideAMailIsStoredAsMsg(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	inner := fakeAtt{Attachment: source.Attachment{FileName: "Forwarded subject", Kind: source.AttachMail}, data: []byte("inner")}
	w.addMail(`me\Inbox`, "m1", 1, inner)
	w.mustRun(t, opts())
	if rows := w.refs("m1"); len(rows) != 1 || rows[0].Type != "msg" || rows[0].UID != md5hex("inner")+".msg" {
		t.Errorf("%+v", rows)
	}
}

func TestAttachmentsAreSavedNewestFirstAndOnlyOnce(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	w.addMail(`me\Inbox`, "m3", 3, file("c.txt", "c"))
	w.addMail(`me\Inbox`, "m2", 2, file("b.txt", "b"))
	w.add(`me\Inbox`, "plain", "<plain>", 10, day(4), "no attachments")
	w.mustRun(t, opts())
	if got := strings.Join(w.src.attCalls, ","); got != "m3,m2,m1" {
		t.Errorf("newest first, and a mail without attachments is never opened for them: %s", got)
	}

	w.src.attCalls = nil
	r := w.mustRun(t, opts())
	if len(w.src.attCalls) != 0 || r.Attachments.Messages != 0 {
		t.Errorf("a mail whose attachments are done is not opened again: %v", w.src.attCalls)
	}
}

func TestAMessageThatIsReadAgainSavesItsAttachmentsAgainOnlyWhenTheyCanHaveChanged(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`meInbox`)
	w.addMail(`meInbox`, "m1", 1, file("a.txt", "version one"))
	w.mustRun(t, opts())
	w.src.attCalls = nil

	// a flag or a category changes the size by a few hundred bytes: the text is read again, the attachments are not
	w.edit(`meInbox`, "m1", func(m *model.Meta) { m.SizeBytes += 400 })
	w.src.atts["m1"] = []fakeAtt{{Attachment: source.Attachment{Position: 1, FileName: "a.txt"}, data: []byte("changed but nobody can tell")}}
	r := w.mustRun(t, opts())
	if r.Updated != 1 || len(w.src.attCalls) != 0 || w.refs("m1")[0].UID != md5hex("version one")+".txt" {
		t.Errorf("a few hundred bytes are no reason to save the attachments again: %+v calls=%v", r, w.src.attCalls)
	}

	// a size that moved by more than that, or another list of names, is
	w.edit(`meInbox`, "m1", func(m *model.Meta) { m.SizeBytes += 50_000 })
	w.src.atts["m1"] = []fakeAtt{{Attachment: source.Attachment{Position: 1, FileName: "a.txt"}, data: []byte("version two")}}
	w.mustRun(t, opts())
	if rows := w.refs("m1"); len(rows) != 1 || rows[0].UID != md5hex("version two")+".txt" {
		t.Errorf("the records follow the new attachment: %+v", rows)
	}
	if stored, _ := filesIn(t, dir); stored != 2 {
		t.Errorf("the old file stays until maillens gc: %d", stored)
	}

	w.src.atts["m1"] = []fakeAtt{{Attachment: source.Attachment{Position: 1, FileName: "a.txt"}, data: []byte("version two")}, {Attachment: source.Attachment{Position: 2, FileName: "b.txt"}, data: []byte("new second")}}
	w.src.content["m1"] = model.Content{Body: "text", AttachmentNames: "a.txt; b.txt"}
	w.src.attCalls = nil
	w.edit(`meInbox`, "m1", func(m *model.Meta) { m.SizeBytes += 100 })
	w.mustRun(t, opts())
	if rows := w.refs("m1"); len(rows) != 2 {
		t.Errorf("another list of names means another look at the attachments: %+v", rows)
	}
}

func TestAnAttachmentOutlookCannotSaveIsRecordedAndRetriedOnRequest(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`me\Inbox`)
	bad := file("broken.xlsx", "x")
	bad.saveErr = errors.New("the attachment is damaged")
	w.addMail(`me\Inbox`, "m1", 1, bad, file("good.txt", "good"))
	r := w.mustRun(t, opts())

	rows := w.refs("m1")
	if len(rows) != 2 || rows[0].State != model.AttError || rows[0].UID != "" || rows[1].State != model.AttSaved {
		t.Errorf("one failure does not stop the others: %+v", rows)
	}
	if r.Attachments.Failed != 1 || r.Attachments.Saved != 1 || r.Attachments.Messages != 1 {
		t.Errorf("%+v", r.Attachments)
	}
	if _, staged := filesIn(t, dir); staged != 0 {
		t.Errorf("a failed save leaves nothing in the staging folder: %d", staged)
	}

	w.src.attCalls = nil
	w.mustRun(t, opts())
	if len(w.src.attCalls) != 0 {
		t.Error("a failure is not retried by accident")
	}

	w.src.atts["m1"][0].saveErr = nil
	o := opts()
	o.RetryFailed = true
	w.mustRun(t, o)
	if rows := w.refs("m1"); rows[0].State != model.AttSaved || rows[0].UID == "" {
		t.Errorf("-retry-failed tries again: %+v", rows)
	}
}

func TestAMailThatVanishedStaysPendingAndAnErrorDoesNotStopTheRun(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	w.addMail(`me\Inbox`, "m2", 2, file("b.txt", "b"))
	w.addMail(`me\Inbox`, "m3", 3, file("c.txt", "c"))
	w.src.attErr["m3"] = fmt.Errorf("gone: %w", source.ErrGone)
	w.src.attErr["m2"] = errors.New("outlook hiccup")
	r := w.mustRun(t, opts())
	if r.Attachments.Gone != 1 || r.Attachments.Failed != 1 || r.Attachments.Messages != 1 {
		t.Errorf("%+v", r.Attachments)
	}
	if w.row("m1").attDone != true || w.row("m2").attDone || w.row("m3").attDone {
		t.Error("the others are done, the two that failed are still pending")
	}

	delete(w.src.attErr, "m2")
	if r := w.mustRun(t, opts()); r.Attachments.Messages != 1 || !w.row("m2").attDone {
		t.Errorf("the next run does what is pending: %+v", r.Attachments)
	}
}

type lowDisk struct{ *attach.Dir }

func (lowDisk) FreeBytes() (int64, error) { return 1 << 20, nil }

func TestSavingStopsWhenTheDiskIsNearlyFull(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.attach.Files = lowDisk{dir}
	w.attach.MinFree = 100 << 20
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	r, err := w.run(opts())
	if err == nil || !strings.Contains(err.Error(), "min_free_mb") {
		t.Fatalf("got %v", err)
	}
	if r.Added != 1 || w.row("m1").attDone || len(w.src.attCalls) != 0 {
		t.Errorf("the text is stored, the attachments wait: %+v", r)
	}
}

func TestWithoutAnAttachmentFolderAttachmentsAreLeftAlone(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	w.mustRun(t, opts())
	if len(w.src.attCalls) != 0 || w.row("m1").attDone {
		t.Error("attachments are only saved when attachments.dir is set")
	}
}

func TestADryRunSavesNoAttachments(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	o := opts()
	o.DryRun = true
	w.mustRun(t, o)
	if stored, _ := filesIn(t, dir); stored != 0 || len(w.src.attCalls) != 0 {
		t.Error("a dry run saves nothing")
	}
}

func TestALimitAlsoLimitsTheAttachmentsOfARun(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	w.addMail(`me\Inbox`, "m2", 2, file("b.txt", "b"))
	w.addMail(`me\Inbox`, "m3", 3, file("c.txt", "c"))
	o := opts()
	o.Limit = 2
	w.mustRun(t, o)
	if got := strings.Join(w.src.attCalls, ","); got != "m3,m2" {
		t.Errorf("the attachments of the two newest messages: %s", got)
	}
	w.src.attCalls = nil
	w.mustRun(t, opts())
	if got := strings.Join(w.src.attCalls, ","); got != "m1" {
		t.Errorf("the next run does the rest: %s", got)
	}
}

func TestMessagesAlreadyStoredBeforeAttachmentsExistGetTheirAttachmentsToo(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	w.mustRun(t, opts()) // a version without attachments saved: the message is stored, attachments are not done

	dir := w.withAttachments(t)
	r := w.mustRun(t, opts())
	if r.Added != 0 || r.Attachments.Messages != 1 || !w.row("m1").attDone {
		t.Errorf("%+v", r)
	}
	if stored, _ := filesIn(t, dir); stored != 1 {
		t.Errorf("%d files", stored)
	}
}

func TestTheTimeSliceLeavesTheRestOfTheAttachmentsForTheNextRun(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	for i := 1; i <= 6; i++ {
		w.addMail(`me\Inbox`, fmt.Sprintf("m%d", i), i, file(fmt.Sprintf("f%d.txt", i), fmt.Sprintf("content %d", i)))
	}
	o := opts()
	o.AttachmentSlice = 150 * time.Second
	// a clock that moves a minute every time it is read: the slice is used up after two messages
	tick := day(20)
	e := &Engine{Src: w.src, DB: w.db, Opt: o, Attach: w.attach, Now: func() time.Time { tick = tick.Add(time.Minute); return tick }}
	r, err := e.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Attachments.Messages != 2 || r.Attachments.Remaining != 4 || strings.Join(w.src.attCalls, ",") != "m6,m5" {
		t.Errorf("the newest two, and four are left for the next run: %+v calls=%v", r.Attachments, w.src.attCalls)
	}
	if r.Added != 6 {
		t.Errorf("the text of every message was stored before the attachments: %+v", r)
	}

	w.src.attCalls = nil
	r = w.mustRun(t, opts()) // no slice, as in "maillens sync"
	if r.Attachments.Messages != 4 || r.Attachments.Remaining != 0 || strings.Join(w.src.attCalls, ",") != "m4,m3,m2,m1" {
		t.Errorf("the next run does the rest: %+v calls=%v", r.Attachments, w.src.attCalls)
	}
}
