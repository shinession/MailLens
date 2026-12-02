package attach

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

	"maillens/internal/model"
)

func sum(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

func openTemp(t *testing.T) *Dir {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "attachments"))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// stage writes a staged file the way Outlook would.
func stage(t *testing.T, d *Dir, content string) string {
	t.Helper()
	p, err := d.TempPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTypeOfTakesTheExtensionAfterTheLastDot(t *testing.T) {
	cases := map[string]string{
		"report.pdf":           "pdf",
		"Report.PDF":           "pdf",
		"archive.tar.gz":       "gz",
		"  spaced.xlsm  ":      "xlsm",
		`C:\dir\name.docx`:     "docx",
		"noextension":          "bin",
		"trailingdot.":         "bin",
		".hidden":              "hidden",
		"weird.p d f":          "bin",
		"long.abcdefghijklmno": "bin",
		"mail.msg":             "msg",
		"":                     "bin",
		"日本語.xlsx":             "xlsx",
		"name.日本":              "bin",
		"dir.with.dots/readme": "bin",
	}
	for in, want := range cases {
		if got := TypeOf(in); got != want {
			t.Errorf("TypeOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOnlyAUidBuildsAPath(t *testing.T) {
	d := openTemp(t)
	good := sum("x") + ".pdf"
	if p, err := d.Path(good); err != nil || p != filepath.Join(d.Root(), good[:2], good) {
		t.Errorf("%q %v", p, err)
	}
	for _, bad := range []string{
		"", "x", sum("x"), sum("x") + ".", sum("x") + ".PDF", sum("x") + ".pdf/../../evil",
		`..\` + good, "../" + good, strings.ToUpper(sum("x")) + ".pdf", sum("x") + ".toolongtype1",
	} {
		if _, err := d.Path(bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
		if _, err := d.File(bad); err == nil {
			t.Errorf("%q must not be opened", bad)
		}
	}
}

func TestCommitFilesTheContentUnderItsMD5AndTypeAndKeepsOneCopy(t *testing.T) {
	d := openTemp(t)
	st, err := d.Commit(stage(t, d, "hello"), "PDF")
	if err != nil {
		t.Fatal(err)
	}
	if st.UID != sum("hello")+".pdf" || st.MD5 != sum("hello") || st.Type != "pdf" || st.Size != 5 || !st.New {
		t.Errorf("%+v", st)
	}
	if size, ok := d.Size(st.UID); !ok || size != 5 {
		t.Errorf("size %d %v", size, ok)
	}

	second := stage(t, d, "hello")
	st2, err := d.Commit(second, "pdf")
	if err != nil || st2.UID != st.UID || st2.New {
		t.Errorf("the same content is not stored twice: %+v %v", st2, err)
	}
	if _, err := os.Stat(second); !errors.Is(err, os.ErrNotExist) {
		t.Error("the staged duplicate is removed")
	}

	other, _ := d.Commit(stage(t, d, "hello"), "txt")
	if other.UID == st.UID || !other.New {
		t.Errorf("another type is another file: %+v", other)
	}
	if odd, _ := d.Commit(stage(t, d, "x"), "not a type!"); !strings.HasSuffix(odd.UID, ".bin") {
		t.Errorf("an unusable type becomes bin: %s", odd.UID)
	}

	entries, _ := os.ReadDir(filepath.Join(d.Root(), tmpName))
	if len(entries) != 0 {
		t.Errorf("nothing is left in the staging folder: %d", len(entries))
	}
}

func TestACommittedEmptyFileIsFine(t *testing.T) {
	d := openTemp(t)
	st, err := d.Commit(stage(t, d, ""), "txt")
	if err != nil || st.Size != 0 || st.MD5 != "d41d8cd98f00b204e9800998ecf8427e" {
		t.Errorf("%+v %v", st, err)
	}
}

func TestADamagedCopyIsReplaced(t *testing.T) {
	d := openTemp(t)
	st, _ := d.Commit(stage(t, d, "complete content"), "txt")
	p, _ := d.Path(st.UID)
	if err := os.WriteFile(p, []byte("compl"), 0o600); err != nil { // a half written file
		t.Fatal(err)
	}
	again, err := d.Commit(stage(t, d, "complete content"), "txt")
	if err != nil || !again.New {
		t.Fatalf("%+v %v", again, err)
	}
	if size, _ := d.Size(st.UID); size != int64(len("complete content")) {
		t.Errorf("the file was replaced by the whole one: %d", size)
	}
}

func TestCommitOfAMissingFileFails(t *testing.T) {
	d := openTemp(t)
	if _, err := d.Commit(filepath.Join(d.Root(), tmpName, "nothing.part"), "txt"); err == nil {
		t.Error("expected an error")
	}
}

func TestRemoveDoesNotMindAMissingFile(t *testing.T) {
	d := openTemp(t)
	st, _ := d.Commit(stage(t, d, "x"), "txt")
	if err := d.Remove(st.UID); err != nil {
		t.Fatal(err)
	}
	if err := d.Remove(st.UID); err != nil {
		t.Errorf("removing twice: %v", err)
	}
	if err := d.Remove("../etc/passwd"); err == nil {
		t.Error("a path is not a uid")
	}
}

func TestSweepTempRemovesOnlyOldLeftovers(t *testing.T) {
	d := openTemp(t)
	old, fresh := stage(t, d, "old"), stage(t, d, "fresh")
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	n, err := d.SweepTemp(24 * time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if _, err := os.Stat(old); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old one is gone")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("a file of a run that is going on stays")
	}
}

func TestOpenRefusesAnEmptyFolderSetting(t *testing.T) {
	if _, err := Open("  "); err == nil {
		t.Error("an empty attachments.dir is no folder")
	}
}

func TestFreeBytesIsMeasured(t *testing.T) {
	d := openTemp(t)
	if n, err := d.FreeBytes(); err != nil || n <= 0 {
		t.Errorf("%d %v", n, err)
	}
}

// ---- the clean up ----

type fakeIndex struct {
	orphans     []model.StoredAttachment
	total       int64
	referenced  map[string]bool // refers to it by now: ForgetAttachment says no
	forgotten   []string
	addedBefore time.Time
}

func (f *fakeIndex) Orphans(_ context.Context, before time.Time) ([]model.StoredAttachment, error) {
	f.addedBefore = before
	return f.orphans, nil
}
func (f *fakeIndex) AttachmentTotal(context.Context) (int64, error) { return f.total, nil }
func (f *fakeIndex) ForgetAttachment(_ context.Context, uid string) (bool, error) {
	if f.referenced[uid] {
		return false, nil
	}
	f.forgotten = append(f.forgotten, uid)
	return true, nil
}

func TestGCRemovesTheFilesNoMessageReferTo(t *testing.T) {
	d := openTemp(t)
	a, _ := d.Commit(stage(t, d, "orphan one"), "txt")
	b, _ := d.Commit(stage(t, d, "orphan two"), "txt")
	kept, _ := d.Commit(stage(t, d, "still used"), "txt")
	missing := model.StoredAttachment{UID: sum("never stored") + ".txt", Size: 7}
	racing, _ := d.Commit(stage(t, d, "referenced meanwhile"), "txt")

	idx := &fakeIndex{
		orphans: []model.StoredAttachment{{UID: a.UID, Size: a.Size}, {UID: b.UID, Size: b.Size}, missing, {UID: racing.UID, Size: racing.Size}},
		total:   10, referenced: map[string]bool{racing.UID: true},
	}
	res, err := d.GC(context.Background(), idx, GCOptions{MinAge: 24 * time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if res.Orphans != 4 || res.Removed != 2 || res.Freed != a.Size+b.Size || res.Missing != 1 || res.Referenced != 1 || res.Stray != 0 {
		t.Errorf("%+v", res)
	}
	for _, uid := range []string{a.UID, b.UID} {
		if _, ok := d.Size(uid); ok {
			t.Errorf("%s should be gone", uid)
		}
	}
	for _, uid := range []string{kept.UID, racing.UID} {
		if _, ok := d.Size(uid); !ok {
			t.Errorf("%s must stay: a message refers to it", uid)
		}
	}
	if got := time.Since(idx.addedBefore); got < 23*time.Hour || got > 25*time.Hour {
		t.Errorf("files younger than the minimum age are left alone: asked for files added before %v ago", got)
	}
}

func TestGCDryRunTouchesNothing(t *testing.T) {
	d := openTemp(t)
	a, _ := d.Commit(stage(t, d, "orphan"), "txt")
	idx := &fakeIndex{orphans: []model.StoredAttachment{{UID: a.UID, Size: a.Size}}, total: 5}
	res, err := d.GC(context.Background(), idx, GCOptions{DryRun: true})
	if err != nil || res.Orphans != 1 || res.Removed != 0 || len(idx.forgotten) != 0 {
		t.Errorf("%+v %v", res, err)
	}
	if _, ok := d.Size(a.UID); !ok {
		t.Error("a dry run removes no file")
	}
}

func TestGCRefusesToRemoveMostOfTheFilesAtOnce(t *testing.T) {
	d := openTemp(t)
	var orphans []model.StoredAttachment
	for i := 0; i < 150; i++ {
		st, _ := d.Commit(stage(t, d, fmt.Sprintf("orphan %d", i)), "txt")
		orphans = append(orphans, model.StoredAttachment{UID: st.UID, Size: st.Size})
	}
	idx := &fakeIndex{orphans: orphans, total: 200} // 75 percent of all files
	if _, err := d.GC(context.Background(), idx, GCOptions{}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("got %v", err)
	}
	if len(idx.forgotten) != 0 {
		t.Error("nothing was touched")
	}
	res, err := d.GC(context.Background(), idx, GCOptions{AllowMass: true})
	if err != nil || res.Removed != 150 {
		t.Errorf("with the override: %+v %v", res, err)
	}

	// a small clean up of a big store is fine, and so is a big share of a small store
	idx2 := &fakeIndex{orphans: orphans[:60], total: 100}
	if _, err := d.GC(context.Background(), idx2, GCOptions{}); err != nil {
		t.Errorf("fewer than 100 files are never refused: %v", err)
	}
}

func TestGCSweepsTheStagingFolder(t *testing.T) {
	d := openTemp(t)
	old := stage(t, d, "left by a killed run")
	past := time.Now().Add(-72 * time.Hour)
	_ = os.Chtimes(old, past, past)
	res, err := d.GC(context.Background(), &fakeIndex{total: 1}, GCOptions{})
	if err != nil || res.TempRemoved != 1 {
		t.Errorf("%+v %v", res, err)
	}
}
