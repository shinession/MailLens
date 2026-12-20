package pg

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

// openRaw connects to the scratch PostgreSQL and drops the test schema, but creates nothing.
func openRaw(t *testing.T) *DB {
	t.Helper()
	dsn := os.Getenv("MAILLENS_TEST_PG")
	if dsn == "" {
		t.Skip("MAILLENS_TEST_PG is not set: the PostgreSQL tests are skipped")
	}
	d, err := OpenDSN(context.Background(), dsn, itSchema, 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() { _, _ = d.pool.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+itSchema+` CASCADE`) }
	drop()
	t.Cleanup(func() { drop(); d.Close() })
	return d
}

func withAttachment(m model.Message) model.Message {
	m.HasAttachments = true
	return m
}

func TestAVersionOneSchemaIsUpgradedInPlace(t *testing.T) {
	d := openRaw(t)
	ctx := context.Background()
	// build the schema the way version 0.1.1 did: migration 1 only, with a stored message
	for _, s := range append([]string{`CREATE SCHEMA {s}`, `CREATE TABLE {s}.schema_version (version integer NOT NULL)`}, migrations[0]...) {
		if _, err := d.pool.Exec(ctx, d.q(s)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.pool.Exec(ctx, d.q(`INSERT INTO {s}.schema_version (version) VALUES (1)`)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, d.q(`
		INSERT INTO {s}.message (store_key, entry_id, folder_path, subject, has_attachments, body)
		VALUES ('mailbox:test', 'OLD', 'box\Inbox', 'Stored by 0.1.1', true, 'body')`)); err != nil {
		t.Fatal(err)
	}

	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.SchemaVersion(ctx); v != LatestSchemaVersion() || v < 2 {
		t.Errorf("version %d", v)
	}
	pending, err := d.PendingAttachments(ctx, "mailbox:test", false)
	if err != nil || len(pending) != 1 || pending[0].EntryID != "OLD" {
		t.Errorf("a message stored before attachments existed is pending: %v %v", pending, err)
	}
	st, err := d.Status(ctx, model.AllMail())
	if err != nil || st.Messages != 1 || st.AttachmentsPending != 1 || st.Mailbox != "" {
		t.Errorf("%+v %v", st, err)
	}
}

func TestBindMailbox(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()

	if err := d.BindMailbox(ctx, "mailbox:me", false); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.Status(ctx, model.AllMail()); st.Mailbox != "" {
		t.Error("checking does not bind")
	}
	if err := d.BindMailbox(ctx, "mailbox:me", true); err != nil {
		t.Fatal(err)
	}
	if st, _ := d.Status(ctx, model.AllMail()); st.Mailbox != "mailbox:me" {
		t.Errorf("bound to %q", st.Mailbox)
	}
	if err := d.BindMailbox(ctx, "mailbox:me", true); err != nil {
		t.Errorf("the same mailbox again: %v", err)
	}

	err := d.BindMailbox(ctx, "mailbox:you", true)
	var mm *store.MailboxMismatch
	if !errors.Is(err, store.ErrMailboxMismatch) || !errors.As(err, &mm) || mm.Bound != "mailbox:me" || mm.Got != "mailbox:you" {
		t.Errorf("another mailbox is refused: %v", err)
	}
	if st, _ := d.Status(ctx, model.AllMail()); st.Mailbox != "mailbox:me" {
		t.Error("a refused binding changes nothing")
	}
}

func TestASchemaFromBeforeTheBindingBelongsToTheMailboxOfItsMessages(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	seed(t, d) // messages of mailbox:test, no binding
	err := d.BindMailbox(ctx, "mailbox:other", true)
	var mm *store.MailboxMismatch
	if !errors.As(err, &mm) || mm.Bound != testStore {
		t.Fatalf("the messages say whose schema it is: %v", err)
	}
	if err := d.BindMailbox(ctx, testStore, true); err != nil {
		t.Errorf("the mailbox of the messages binds it: %v", err)
	}
	if st, _ := d.Status(ctx, model.AllMail()); st.Mailbox != testStore {
		t.Errorf("bound to %q", st.Mailbox)
	}
}

func TestThePrefixOfAPstKeyIsNotAMailbox(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	m := msg("P", `pst\Inbox`, "From a data file", "x", day(10, 1))
	m.StoreKey = `pst:d:\mail\old.pst`
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if err := d.BindMailbox(ctx, "mailbox:me", true); err != nil {
		t.Errorf("only messages of a mailbox decide whose schema it is: %v", err)
	}
}

func TestScanStatesRoundTrip(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	if got, err := d.ScanStates(ctx, testStore); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	a := model.ScanState{FolderPath: `box\Inbox`, Watermark: day(11, 20), ItemCount: 120, IndexedCount: 118, LastFullAt: day(11, 19), ItemRule: 3}
	b := model.ScanState{FolderPath: `box\Sent`, ItemCount: -1}
	if err := d.SaveScanStates(ctx, testStore, []model.ScanState{a, b}, nil); err != nil {
		t.Fatal(err)
	}
	other := model.ScanState{FolderPath: `box\Inbox`, ItemCount: 5}
	if err := d.SaveScanStates(ctx, "mailbox:another", []model.ScanState{other}, nil); err != nil {
		t.Fatal(err)
	}

	got, err := d.ScanStates(ctx, testStore)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	if g := got[`box\Inbox`]; !g.Watermark.Equal(a.Watermark) || g.ItemCount != 120 || g.IndexedCount != 118 || !g.LastFullAt.Equal(a.LastFullAt) || g.ItemRule != 3 {
		t.Errorf("%+v", g)
	}
	if g := got[`box\Sent`]; !g.Watermark.IsZero() || !g.LastFullAt.IsZero() || g.ItemCount != -1 || g.ItemRule != 0 {
		t.Errorf("a state without times: %+v", g)
	}

	a.ItemCount, a.Watermark, a.ItemRule = 121, day(11, 21), 4
	if err := d.SaveScanStates(ctx, testStore, []model.ScanState{a}, []string{`box\Sent`}); err != nil {
		t.Fatal(err)
	}
	got, _ = d.ScanStates(ctx, testStore)
	if len(got) != 1 || got[`box\Inbox`].ItemCount != 121 || !got[`box\Inbox`].Watermark.Equal(day(11, 21)) || got[`box\Inbox`].ItemRule != 4 {
		t.Errorf("saved again, and a folder forgotten: %+v", got)
	}
	if o, _ := d.ScanStates(ctx, "mailbox:another"); len(o) != 1 {
		t.Error("the states of another store are not touched")
	}
}

// A database of version 6 is what 0.3.3 leaves behind: its scans read mail only, which is rule 0, so that the next run of a
// version with another rule scans completely (engine.ItemRule). Nothing else changes, and the previous program still works on
// the new schema: what it saves has no rule, and the run after it scans completely again.
func TestMigrationSevenMarksTheScansThatReadMailOnly(t *testing.T) {
	d := openITAt(t, 6)
	ctx := context.Background()
	old := `INSERT INTO {s}.scan_state (store_key, folder_path, watermark, item_count, indexed_count, last_full_at)
		VALUES ('mailbox:test', 'box\Inbox', now(), 2, 2, now())`
	if _, err := d.pool.Exec(ctx, d.q(old)); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.SchemaVersion(ctx); v != LatestSchemaVersion() || v < 7 {
		t.Fatalf("version %d", v)
	}
	states, err := d.ScanStates(ctx, "mailbox:test")
	s := states[`box\Inbox`]
	if err != nil || len(states) != 1 || s.ItemRule != 0 || s.Watermark.IsZero() || s.LastFullAt.IsZero() || s.ItemCount != 2 {
		t.Errorf("%+v %v", states, err)
	}
	if _, err := d.pool.Exec(ctx, d.q(`INSERT INTO {s}.scan_state (store_key, folder_path, watermark, item_count, indexed_count, last_full_at)
		VALUES ('mailbox:test', 'box\Sent', now(), 1, 1, now())`)); err != nil {
		t.Errorf("the statement of the version before: %v", err)
	}
	if err := d.Migrate(ctx); err != nil { // a second run changes nothing
		t.Fatal(err)
	}
}

func TestFolderCounts(t *testing.T) {
	d := openIT(t)
	seed(t, d)
	got, err := d.FolderCounts(context.Background(), testStore)
	if err != nil || got[`box\Inbox`] != 1 || got[`box\Inbox\Social`] != 1 || got[`archive\Inbox`] != 1 || len(got) != 4 {
		t.Errorf("%v %v", got, err)
	}
	if other, _ := d.FolderCounts(context.Background(), "mailbox:none"); len(other) != 0 {
		t.Error("another store has no folders here")
	}
}

func rowsOf(uid string, name string, pos int) model.AttachmentRow {
	return model.AttachmentRow{Position: pos, FileName: name, Size: 10, UID: uid, MD5: uid[:32], Type: uid[33:], State: model.AttSaved}
}

const (
	uidA = "0123456789abcdef0123456789abcdef.pdf"
	uidB = "fedcba9876543210fedcba9876543210.xlsx"
)

func TestAttachmentsArePendingUntilSavedAndSharedBetweenMessages(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	older := withAttachment(msg("A", `box\Inbox`, "older", "x", day(11, 1)))
	newer := withAttachment(msg("B", `box\Inbox`, "newer", "x", day(11, 5)))
	plain := msg("C", `box\Inbox`, "plain", "x", day(11, 9))
	broken := withAttachment(msg("D", `box\Inbox`, "unreadable", "", day(11, 8)))
	broken.FetchError = "corrupt"
	if err := d.Upsert(ctx, []model.Message{older, newer, plain, broken}); err != nil {
		t.Fatal(err)
	}

	pending, err := d.PendingAttachments(ctx, testStore, false)
	if err != nil || len(pending) != 2 || pending[0].EntryID != "B" || pending[1].EntryID != "A" {
		t.Fatalf("newest first; mail without attachments and unreadable mail are not pending: %v %v", pending, err)
	}
	if other, _ := d.PendingAttachments(ctx, "mailbox:none", false); len(other) != 0 {
		t.Error("only the store that was asked for")
	}

	rows := []model.AttachmentRow{
		rowsOf(uidA, "Report.pdf", 1),
		{Position: 2, FileName: "setup.exe", Size: 99, State: model.AttSkippedType},
	}
	if err := d.SaveAttachments(ctx, pending[0].ID, rows); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveAttachments(ctx, pending[1].ID, []model.AttachmentRow{rowsOf(uidA, "copy of report.pdf", 1)}); err != nil {
		t.Fatal(err)
	}
	if left, _ := d.PendingAttachments(ctx, testStore, false); len(left) != 0 {
		t.Errorf("both are done: %v", left)
	}

	refs, err := d.MessageAttachments(ctx, pending[0].ID, model.AllMail())
	if err != nil || len(refs) != 2 || refs[0].UID != uidA || refs[0].FileName != "Report.pdf" || refs[1].UID != "" || refs[1].State != model.AttSkippedType || refs[1].Size != 99 {
		t.Errorf("%+v %v", refs, err)
	}
	if n, _ := d.AttachmentTotal(ctx); n != 1 {
		t.Errorf("two messages, one file: %d", n)
	}

	// saving again replaces the records of the message
	if err := d.SaveAttachments(ctx, pending[0].ID, []model.AttachmentRow{rowsOf(uidB, "other.xlsx", 1)}); err != nil {
		t.Fatal(err)
	}
	refs, _ = d.MessageAttachments(ctx, pending[0].ID, model.AllMail())
	if len(refs) != 1 || refs[0].UID != uidB {
		t.Errorf("%+v", refs)
	}

	if err := d.SaveAttachments(ctx, 987654, nil); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a message that is gone: %v", err)
	}
}

func TestAReplacedMessageHasItsAttachmentsSavedAgainOnlyWhenTheyCanHaveChanged(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	m := withAttachment(msg("A", `boxInbox`, "mail", "x", day(11, 1)))
	m.AttachmentNames = "a.pdf"
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	p, _ := d.PendingAttachments(ctx, testStore, false)
	done := func() {
		t.Helper()
		p, _ = d.PendingAttachments(ctx, testStore, false)
		if err := d.SaveAttachments(ctx, p[0].ID, []model.AttachmentRow{rowsOf(uidA, "a.pdf", 1)}); err != nil {
			t.Fatal(err)
		}
	}
	pending := func() bool { l, _ := d.PendingAttachments(ctx, testStore, false); return len(l) > 0 }
	done()

	if err := d.UpdateMeta(ctx, []model.MetaUpdate{{ID: p[0].ID, FolderPath: `boxArchive`, ModifiedAt: day(11, 2), Importance: 1}}); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Error("a change of flags does not make the attachments pending again")
	}

	m.Body = "the text changed, the size is the same"
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Error("a message that is read again with the same attachments keeps them")
	}

	m.SizeBytes += 400 // a flag or a category
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Error("a few hundred bytes more or less are no reason to save the attachments again")
	}

	m.SizeBytes += 100_000
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if !pending() {
		t.Error("a size that moved by a lot means other attachments")
	}
	done()

	m.AttachmentNames = "a.pdf; b.pdf"
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if l, _ := d.PendingAttachments(ctx, testStore, false); len(l) != 1 || l[0].ID != p[0].ID {
		t.Errorf("another list of names: pending again, with the same id: %v", l)
	}
	done()

	m.HasAttachments = false
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Error("a message without attachments is never pending")
	}
}

func TestRetryPutsMessagesWithFailedAttachmentsBack(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	if err := d.Upsert(ctx, []model.Message{withAttachment(msg("A", `box\Inbox`, "mail", "x", day(11, 1)))}); err != nil {
		t.Fatal(err)
	}
	p, _ := d.PendingAttachments(ctx, testStore, false)
	if err := d.SaveAttachments(ctx, p[0].ID, []model.AttachmentRow{{Position: 1, FileName: "x.pdf", State: model.AttError}}); err != nil {
		t.Fatal(err)
	}
	if left, _ := d.PendingAttachments(ctx, testStore, false); len(left) != 0 {
		t.Error("a failure is not retried by accident")
	}
	if left, _ := d.PendingAttachments(ctx, testStore, true); len(left) != 1 {
		t.Error("retry brings it back")
	}
}

func TestDeletingAMessageLeavesTheFileRecordForTheCleanUp(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	a := withAttachment(msg("A", `box\Inbox`, "first", "x", day(11, 1)))
	b := withAttachment(msg("B", `box\Inbox`, "second", "x", day(11, 2)))
	if err := d.Upsert(ctx, []model.Message{a, b}); err != nil {
		t.Fatal(err)
	}
	p, _ := d.PendingAttachments(ctx, testStore, false) // B, A
	if err := d.SaveAttachments(ctx, p[0].ID, []model.AttachmentRow{rowsOf(uidA, "shared.pdf", 1)}); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveAttachments(ctx, p[1].ID, []model.AttachmentRow{rowsOf(uidA, "shared.pdf", 1), rowsOf(uidB, "only a.xlsx", 2)}); err != nil {
		t.Fatal(err)
	}

	future := time.Now().Add(time.Hour)
	if o, err := d.Orphans(ctx, future); err != nil || len(o) != 0 {
		t.Fatalf("both files are referred to: %v %v", o, err)
	}
	if err := d.Delete(ctx, []int64{p[1].ID}); err != nil { // the message that has both
		t.Fatal(err)
	}
	if refs, _ := d.MessageAttachments(ctx, p[1].ID, model.AllMail()); len(refs) != 0 {
		t.Error("the records of a deleted message go with it")
	}
	orphans, err := d.Orphans(ctx, future)
	if err != nil || len(orphans) != 1 || orphans[0].UID != uidB || orphans[0].Size != 10 {
		t.Fatalf("only the file nobody refers to any more: %v %v", orphans, err)
	}
	if o, _ := d.Orphans(ctx, time.Now().Add(-time.Hour)); len(o) != 0 {
		t.Error("a file younger than the minimum age is left alone")
	}

	if removed, err := d.ForgetAttachment(ctx, uidA); err != nil || removed {
		t.Errorf("a file that a message refers to is never forgotten: %v %v", removed, err)
	}
	if removed, err := d.ForgetAttachment(ctx, uidB); err != nil || !removed {
		t.Errorf("%v %v", removed, err)
	}
	if n, _ := d.AttachmentTotal(ctx); n != 1 {
		t.Errorf("%d files known", n)
	}
	if removed, err := d.ForgetAttachment(ctx, uidB); err != nil || removed {
		t.Errorf("forgetting twice: %v %v", removed, err)
	}
}

func TestStatusCountsTheAttachments(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	if err := d.Upsert(ctx, []model.Message{
		withAttachment(msg("A", `box\Inbox`, "one", "x", day(11, 1))),
		withAttachment(msg("B", `box\Inbox`, "two", "x", day(11, 2))),
	}); err != nil {
		t.Fatal(err)
	}
	p, _ := d.PendingAttachments(ctx, testStore, false)
	if err := d.SaveAttachments(ctx, p[0].ID, []model.AttachmentRow{rowsOf(uidA, "a.pdf", 1)}); err != nil {
		t.Fatal(err)
	}
	st, err := d.Status(ctx, model.AllMail())
	if err != nil || st.Attachments != 1 || st.AttachmentBytes != 10 || st.AttachmentsPending != 1 {
		t.Errorf("%+v %v", st, err)
	}
}
