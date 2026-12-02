package outlook

// The whole chain against a real Outlook: Outlook, the engine, PostgreSQL and the attachment folder. It uses the scratch
// store and the helpers of outlook_integration_windows_test.go (read the warning at the top of that file), and a scratch
// PostgreSQL (MAILLENS_TEST_PG).

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/attach"
	"maillens/internal/engine"
	"maillens/internal/model"
	"maillens/internal/store/pg"
)

// This is what the program does, against a scratch store with invented mail: the first run, runs that look for changes
// only, a new mail with a mail attached to it, a change of flags, a move, a deletion, the clean up of the attachment
// folder, and a complete scan at the end that must find nothing to do.
func TestOutlookEndToEnd(t *testing.T) {
	dsn := os.Getenv("MAILLENS_TEST_PG")
	if dsn == "" {
		t.Skip("MAILLENS_TEST_PG is not set")
	}
	sc := newScratch(t)
	ctx := sc.ctx

	const schema = "maillens_it_outlook"
	dropSchema := func() {
		if conn, err := pgx.Connect(ctx, dsn); err == nil {
			_, _ = conn.Exec(ctx, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
			_ = conn.Close(ctx)
		}
	}
	dropSchema()
	t.Cleanup(dropSchema)
	db, err := pg.OpenDSN(ctx, dsn, schema, 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	files, err := attach.Open(filepath.Join(sc.dir, "attachments"))
	if err != nil {
		t.Fatal(err)
	}

	opt := engine.Options{
		StoreFilter: sc.name, MirrorDeletions: true, MassDeletePercent: 90, MassDeleteMin: 100, BodyMaxChars: 100000, BatchSize: 10,
		Incremental: true, WatermarkOverlap: 30 * time.Minute, FullScanEvery: 24 * time.Hour, CheckCounts: true,
	}
	run := func(what string, mod func(*engine.Options)) engine.Result {
		t.Helper()
		o := opt
		if mod != nil {
			mod(&o)
		}
		e := &engine.Engine{
			Src: sc.src, DB: db, Opt: o,
			Attach: &engine.Attachments{Files: files, SkipTypes: map[string]bool{"zip": true}},
		}
		start := time.Now()
		r, err := e.Run(ctx)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		t.Logf("%s (%s): %+v", what, time.Since(start).Round(time.Millisecond), r)
		return r
	}
	find := func(word string) model.Hit {
		t.Helper()
		res, err := db.Search(ctx, model.SearchParams{Scope: model.AllMail(), Query: word, Sort: "date", Limit: 10})
		if err != nil || len(res.Hits) != 1 {
			t.Fatalf("search %q: %d hits, %v", word, len(res.Hits), err)
		}
		return res.Hits[0]
	}
	deleteItem := func(entryID string) {
		t.Helper()
		if err := sc.item(entryID, func(it *obj) error {
			v, err := it.call("Delete")
			if err == nil {
				_ = v.Clear()
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}

	a := sc.writeFile("a.txt", "shared content")
	b := sc.writeFile("b.xlsx", "spreadsheet bytes")
	zipped := sc.writeFile("bundle.zip", "PK this is skipped by type")
	numbered := sc.writeFile("image001.png", "a signature picture")
	logo := sc.writeFile("logo.png", "a picture that is a real attachment")
	acopy := sc.writeFile("a-copy.txt", "shared content")

	alphaID := sc.mailFull("Inbox2", mailSpec{subject: "alpha", body: "alpha text", messageID: "<alpha@maillens.test>",
		files: []string{a, b, zipped, numbered, logo}})
	bravoID := sc.mailFull("Inbox2", mailSpec{subject: "bravo", body: "bravo text", messageID: "<bravo@maillens.test>", files: []string{acopy}})
	charlieID := sc.mailFull("Inbox2", mailSpec{subject: "charlie", body: "charlie text", messageID: "<charlie@maillens.test>"})

	// 1. the first run reads everything
	r := run("first run", nil)
	if r.Added != 3 || r.FullFolders != 1 || r.Failed != 0 {
		t.Errorf("the first run: %+v", r)
	}
	if r.Attachments.Messages != 2 || r.Attachments.Saved != 3 || r.Attachments.Known != 1 || r.Attachments.Skipped != 1 || r.Attachments.Failed != 0 {
		t.Errorf("three files saved, one shared by two mails, one skipped by its type: %+v", r.Attachments)
	}
	alpha, bravo := find("alpha"), find("bravo")
	refs, err := db.MessageAttachments(ctx, alpha.ID, model.AllMail())
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != 4 || refs[0].State != model.AttSaved || refs[1].State != model.AttSaved || refs[2].State != model.AttSkippedType || refs[2].UID != "" || refs[3].State != model.AttSaved {
		t.Fatalf("alpha lists a.txt, b.xlsx, bundle.zip (skipped) and logo.png; image001.png is a signature picture and not listed: %+v", refs)
	}
	bravoRefs, _ := db.MessageAttachments(ctx, bravo.ID, model.AllMail())
	if len(bravoRefs) != 1 || bravoRefs[0].UID != refs[0].UID || bravoRefs[0].FileName != "a-copy.txt" {
		t.Errorf("a copy with another name is the same file: %+v vs %+v", bravoRefs, refs[0])
	}
	if m, err := db.Message(ctx, alpha.ID, model.AllMail()); err != nil || m.AttachmentNames != "a.txt; b.xlsx; bundle.zip; logo.png" {
		t.Errorf("the names of the attachments (image001.png is not one): %q %v", m.AttachmentNames, err)
	}
	f, err := files.File(refs[0].UID)
	if err != nil {
		t.Fatal(err)
	}
	buf, _ := io.ReadAll(f)
	_ = f.Close()
	if string(buf) != "shared content" || !strings.HasSuffix(refs[0].UID, ".txt") {
		t.Errorf("the saved file holds what the attachment holds: %q (%s)", buf, refs[0].UID)
	}
	if st, _ := db.Status(ctx, model.AllMail()); st.Attachments != 3 || st.AttachmentsPending != 0 {
		t.Errorf("%+v", st)
	}

	// 2. nothing changed: only a scan for changes, nothing read
	r = run("nothing changed", nil)
	if r.FullFolders != 0 || r.ChangeFolders != 1 || r.Added+r.Updated+r.Moved+r.Deleted != 0 || r.Unchanged != 3 || r.Attachments.Messages != 0 {
		t.Errorf("an idle run: %+v", r)
	}

	// 3. a new mail, with a mail attached to it, is found by the scan for changes
	deltaID := sc.mailFull("Inbox2", mailSpec{subject: "delta", body: "delta text", messageID: "<delta@maillens.test>",
		files: []string{b}, embedded: []string{"inner mail subject"}})
	r = run("a new mail", nil)
	if r.Added != 1 || r.FullFolders != 0 || r.Attachments.Messages != 1 {
		t.Errorf("a new mail: %+v", r)
	}
	delta := find("delta")
	dRefs, _ := db.MessageAttachments(ctx, delta.ID, model.AllMail())
	if len(dRefs) != 2 || dRefs[0].UID != refs[1].UID || dRefs[1].State != model.AttSaved || !strings.HasSuffix(dRefs[1].UID, ".msg") {
		t.Errorf("delta: b.xlsx is the file alpha has, and the mail inside is stored as .msg: %+v", dRefs)
	}

	// 4. a category: the text is read again, the attachments are not
	if err := sc.item(alphaID, func(it *obj) error {
		if err := put(it, "Categories", "Blue category"); err != nil {
			return err
		}
		v, err := it.call("Save")
		if err == nil {
			_ = v.Clear()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r = run("a category", nil)
	if r.FullFolders != 0 || r.Updated != 1 || r.Added != 0 || r.Attachments.Messages != 0 {
		t.Errorf("a flag or a category: %+v", r)
	}

	// 5. a move to another folder is followed, and the attachments stay
	sc.folder("Archive2", func(*obj) error { return nil })
	if err := sc.src.do(ctx, func() error {
		ref := sc.src.stores[sc.key]
		item, err := sc.src.ns.callChild("GetItemFromID", bravoID, ref.storeID)
		if err != nil {
			return err
		}
		defer item.release()
		dest, err := scratchFolder(ref, "Archive2")
		if err != nil {
			return err
		}
		defer dest.release()
		moved, err := item.callChild("Move", dest.d)
		if err == nil {
			moved.release()
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	r = run("a move", nil)
	if r.Moved != 1 || r.Added != 0 || r.Deleted != 0 || r.Attachments.Messages != 0 {
		t.Errorf("the move is followed, nothing is read again: %+v", r)
	}
	if again, _ := db.MessageAttachments(ctx, bravo.ID, model.AllMail()); len(again) != 1 || again[0].UID != refs[0].UID {
		t.Errorf("the attachments of the moved message are still there: %+v", again)
	}
	if m, _ := db.Message(ctx, bravo.ID, model.AllMail()); !strings.HasSuffix(m.FolderPath, `\Archive2`) {
		t.Errorf("bravo is in %q", m.FolderPath)
	}

	// 6. a deleted mail is found because the item count of its folder changed
	deleteItem(charlieID)
	r = run("a deletion", nil)
	if r.Deleted != 1 || r.FullFolders < 1 {
		t.Errorf("the deletion is mirrored at once: %+v", r)
	}

	// 7. a deleted mail leaves its attachment files for the clean up, which spares what another mail carries
	deleteItem(alphaID)
	r = run("alpha deleted", nil)
	if r.Deleted != 1 {
		t.Errorf("%+v", r)
	}
	if orphans, err := db.Orphans(ctx, time.Now().Add(time.Hour)); err != nil || len(orphans) != 1 {
		t.Fatalf("only logo.png was alpha's alone: a.txt is still carried by bravo and b.xlsx by delta: %v %v", orphans, err)
	}
	deleteItem(deltaID)
	run("delta deleted", nil)
	gc, err := files.GC(ctx, db, attach.GCOptions{AllowMass: true})
	if err != nil || gc.Orphans != 3 || gc.Removed != 3 {
		t.Errorf("the picture, the xlsx and the .msg file are orphans now: %+v %v", gc, err)
	}
	if _, ok := files.Size(refs[0].UID); !ok {
		t.Error("a.txt is still carried by bravo and must stay")
	}
	if _, ok := files.Size(refs[1].UID); ok {
		t.Error("b.xlsx is carried by no mail any more and must be gone")
	}

	// 8. a complete scan at the end finds nothing to do
	r = run("complete scan", func(o *engine.Options) { o.Full = true })
	if r.Added+r.Updated+r.Moved+r.Deleted != 0 || r.Unchanged != 1 || r.FullFolders != 2 || r.Attachments.Messages != 0 {
		t.Errorf("the index agrees with Outlook: %+v", r)
	}
}
