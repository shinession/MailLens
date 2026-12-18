package pg

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"maillens/internal/model"
	"maillens/internal/store"
)

// The whole mailbox uses the fixture of multi_test.go: A (owner@) is private, B (boss@) shared, C (carol@) private.

func TestAWholeMailboxIsSeenByThePeopleItIsSharedWithOnly(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	carol := f.scopeOf(t, ownerC)
	if got := sorted(keysOf(f.search(t, una))); !slices.Equal(got, []string{"b1", "b2", "b4"}) {
		t.Fatalf("before any share una sees %v", got)
	}

	// C is private: shared whole with una, she sees all of it, without what only the owner sees
	n, err := f.m.ShareMailbox(ctx, carol, f.nc, []string{" Una@Example.com "}, "CA01C01")
	if err != nil || n != 1 {
		t.Fatalf("share C with una: %d %v", n, err)
	}
	if n, err := f.m.ShareMailbox(ctx, carol, f.nc, []string{una}, "CA01C01"); err != nil || n != 0 {
		t.Errorf("the same share again: %d %v", n, err)
	}
	boxes, err := f.m.Mailboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range boxes {
		switch {
		case b.Number == f.nc && (len(b.Readers) != 1 || b.Readers[0].Key != una || b.Readers[0].By != "CA01C01" || b.Readers[0].At.IsZero()):
			t.Errorf("the readers of C: %+v", b.Readers)
		case b.Number != f.nc && len(b.Readers) != 0:
			t.Errorf("the readers of %d: %+v", b.Number, b.Readers)
		}
	}
	hits := f.search(t, una)
	if got := sorted(keysOf(hits)); !slices.Equal(got, []string{"b1", "b2", "b4", "c1"}) {
		t.Fatalf("una sees %v", got)
	}
	if h := hits["c1"]; h.Own || h.Unread || h.Shared || h.Mailbox != f.nc {
		t.Errorf("c1 for una: %+v", h)
	}
	// the mail that comes later, which una has no part in
	later := mail("c2", `C\Inbox`, "Later widgets", "<c2@example.com>", []string{ownerC}, day(11, 7))
	later.BccNames = "Secret Sam"
	if err := f.c.Upsert(ctx, []model.Message{later}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := f.c.pool.QueryRow(ctx, f.c.q(`UPDATE {s}.message SET people = $1, unread = true, bcc_addrs = $2 WHERE entry_id = 'c2' RETURNING id`),
		[]string{ownerC}, []string{"sam@example.com"}).Scan(&id); err != nil {
		t.Fatal(err)
	}
	f.ids["c2"] = model.GlobalID(f.nc, id)
	if got := sorted(keysOf(f.search(t, una))); !slices.Equal(got, []string{"b1", "b2", "b4", "c1", "c2"}) {
		t.Errorf("una sees %v after new mail", got)
	}
	m, err := f.m.Message(ctx, f.gid("c2"), f.scopeOf(t, una))
	if err != nil || m.Own || m.Mailbox != f.nc {
		t.Errorf("c2 opened by una: own %v mailbox %d %v", m.Own, m.Mailbox, err)
	}
	if n, err := f.m.Count(ctx, f.scopeOf(t, una)); err != nil || n != 5 {
		t.Errorf("count for una: %d %v", n, err)
	}
	folders, err := f.m.Folders(ctx, f.scopeOf(t, una))
	if err != nil || !slices.Equal(folders, []model.FolderCount{{Path: `B\Inbox`, Count: 3}, {Path: `C\Inbox`, Count: 2}}) {
		t.Errorf("folders for una: %v %v", folders, err)
	}
	// nobody else: not the owner of A, not somebody without an account of their own
	for _, who := range []string{ownerA, ownerB, "nobody@example.com"} {
		if _, ok := f.search(t, who)["c2"]; ok {
			t.Errorf("%s sees c2", who)
		}
	}

	// una may read, not act as the owner: no state of the index, no share, no change of who reads it
	if _, err := f.m.Status(ctx, f.scopeOf(t, una)); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("the state of the index for una: %v", err)
	}
	if _, _, err := f.m.Share(ctx, f.scopeOf(t, una), []int64{f.gid("c2")}, []string{"x@example.com"}, "UN01U01"); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("una shares c2 on: %v", err)
	}
	if _, err := f.m.ShareMailbox(ctx, f.scopeOf(t, una), f.nc, []string{"x@example.com"}, "UN01U01"); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("una shares C on: %v", err)
	}
	if _, err := f.m.UnshareMailbox(ctx, f.scopeOf(t, una), f.nc, nil); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("una takes C back from everybody: %v", err)
	}
	if _, err := f.m.ShareMailbox(ctx, f.scopeOf(t, ownerA), f.nc, []string{"x@example.com"}, "OW01A01"); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("the owner of A shares C: %v", err)
	}
	if _, err := f.m.ShareMailbox(ctx, carol, 4000, []string{"x@example.com"}, "CA01C01"); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("a mailbox that is not there: %v", err)
	}
	for _, bad := range [][]string{nil, {model.ShareEveryone}, {"no address"}, {una, ""}} {
		if _, err := f.m.ShareMailbox(ctx, carol, f.nc, bad, "CA01C01"); err == nil {
			t.Errorf("a share of C with %q was taken", bad)
		}
	}

	// the limit: 50 people, una and 49 more; one more is refused and changes nothing
	var more []string
	for i := 0; i < model.MaxMailboxReaders-1; i++ {
		more = append(more, fmt.Sprintf("p%02d@example.com", i))
	}
	if n, err := f.m.ShareMailbox(ctx, carol, f.nc, more, "CA01C01"); err != nil || n != int64(len(more)) {
		t.Fatalf("share C with %d more: %d %v", len(more), n, err)
	}
	if _, err := f.m.ShareMailbox(ctx, carol, f.nc, []string{"one.more@example.com", una}, "CA01C01"); !errors.Is(err, ErrTooManyReaders) {
		t.Errorf("one person past the limit: %v", err)
	}
	if b := f.box(t, f.nc); len(b.Readers) != model.MaxMailboxReaders || b.HasReader("one.more@example.com") {
		t.Errorf("after the refused share C has %d readers", len(b.Readers))
	}

	// taken back: from una at once, then from everybody
	if n, err := f.m.UnshareMailbox(ctx, carol, f.nc, []string{"UNA@example.com"}); err != nil || n != 1 {
		t.Errorf("take C back from una: %d %v", n, err)
	}
	if got := sorted(keysOf(f.search(t, una))); !slices.Equal(got, []string{"b1", "b2", "b4"}) {
		t.Errorf("una sees %v after C was taken back", got)
	}
	if n, err := f.m.UnshareMailbox(ctx, carol, f.nc, nil); err != nil || n != int64(len(more)) {
		t.Errorf("take C back from everybody: %d %v", n, err)
	}
	if b := f.box(t, f.nc); len(b.Readers) != 0 {
		t.Errorf("C is still shared with %d people", len(b.Readers))
	}
}

// box is the entry of the register of the mailbox with the number, as the page reads it.
func (f *registerFixture) box(t *testing.T, number int) model.Mailbox {
	t.Helper()
	boxes, err := f.m.Mailboxes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range boxes {
		if b.Number == number {
			return b
		}
	}
	t.Fatalf("mailbox %d is not on the page", number)
	return model.Mailbox{}
}

// A mailbox whose index an older maillens left at version 5 (no table of the shares) can be shared whole all the same: the
// people are in the register, not in the index.
func TestAWholeMailboxOfAnOlderIndexIsShared(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxShared)
	if _, err := f.c.pool.Exec(ctx, f.c.q(`DROP TABLE {s}.share; DELETE FROM {s}.schema_version WHERE version >= 6`)); err != nil {
		t.Fatal(err)
	}
	f.m.Refresh()
	if b := f.box(t, f.nc); b.Shares {
		t.Fatal("C still holds shares")
	}
	if _, err := f.m.ShareMailbox(ctx, f.scopeOf(t, ownerC), f.nc, []string{ownerB}, "CA01C01"); err != nil {
		t.Fatal(err)
	}
	sc := f.scopeOf(t, ownerB)
	if in := sc.Mailboxes[f.nc]; !in.Whole || len(in.Shared) != 0 || len(in.Addrs) != 0 {
		t.Fatalf("the scope of the owner of B in C: %+v", in)
	}
	if _, ok := f.search(t, ownerB)["c1"]; !ok {
		t.Error("the owner of B does not see c1 of the older index shared whole with him")
	}
	if m, err := f.m.Message(ctx, f.gid("c1"), sc); err != nil || m.Own {
		t.Errorf("c1 opened by the owner of B: own %v %v", m.Own, err)
	}
}

// A register that an older maillens made has no table of the people: the page reads none, and the first share makes it.
func TestAnOlderRegisterGetsTheTableOfReaders(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	for _, sql := range []string{`DROP TABLE ` + RegistrySchema + `.mailbox_reader`, `DELETE FROM ` + RegistrySchema + `.schema_version WHERE version >= 2`} {
		if _, err := f.a.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	f.m.Refresh()
	if b := f.box(t, f.nc); len(b.Readers) != 0 {
		t.Fatalf("readers without a table: %+v", b.Readers)
	}
	if n, err := f.m.UnshareMailbox(ctx, f.scopeOf(t, ownerC), f.nc, nil); err != nil || n != 0 {
		t.Errorf("taking back without a table: %d %v", n, err)
	}
	if n, err := f.m.ShareMailbox(ctx, f.scopeOf(t, ownerC), f.nc, []string{una}, "CA01C01"); err != nil || n != 1 {
		t.Fatalf("the first share: %d %v", n, err)
	}
	if b := f.box(t, f.nc); !b.HasReader(una) {
		t.Errorf("una is not a reader of C: %+v", b.Readers)
	}
	var v int
	if err := f.a.pool.QueryRow(ctx, `SELECT max(version) FROM `+RegistrySchema+`.schema_version`).Scan(&v); err != nil || v != len(registryMigrations) {
		t.Errorf("the version of the register: %d %v", v, err)
	}
	// a mailbox that leaves the register takes its people with it
	if _, err := f.a.pool.Exec(ctx, `DELETE FROM `+RegistrySchema+`.mailbox WHERE number = $1`, f.nc); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := f.a.pool.QueryRow(ctx, `SELECT count(*) FROM `+RegistrySchema+`.mailbox_reader`).Scan(&left); err != nil || left != 0 {
		t.Errorf("readers of a mailbox that is gone: %d %v", left, err)
	}
}

func TestAllSharesOfAPersonAreTakenBackAtOnce(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	owner := f.scopeOf(t, ownerA)
	if _, _, err := f.m.Share(ctx, owner, []int64{f.gid("a1"), f.gid("a2")}, []string{una}, "OW01A01"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.m.Share(ctx, owner, []int64{f.gid("a2"), f.gid("a3")}, []string{model.ShareEveryone, ownerC}, "OW01A01"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.m.Share(ctx, f.scopeOf(t, ownerB), []int64{f.gid("b3")}, []string{una}, "BO01B01"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.m.Share(ctx, owner, []int64{f.gid("a1")}, []string{ownerC}, "OW01A01"); err != nil {
		t.Fatal(err)
	}
	// everybody first, whatever the counts, then the most, then by address
	counts, mails, err := f.m.ShareCounts(ctx, owner)
	want := []model.ShareCount{{Key: model.ShareEveryone, Mails: 2}, {Key: ownerC, Mails: 3}, {Key: una, Mails: 2}}
	if err != nil || mails != 3 || !slices.Equal(counts, want) {
		t.Errorf("the counts: %+v %d %v", counts, mails, err)
	}
	if _, err := f.m.UnshareAll(ctx, owner, nil); err == nil {
		t.Error("taking back without keys was taken")
	}
	if n, err := f.m.UnshareAll(ctx, f.scopeOf(t, una), []string{una}); err != nil || n != 0 {
		t.Errorf("una owns nothing to take back: %d %v", n, err)
	}
	if n, err := f.m.UnshareAll(ctx, owner, []string{"UNA@example.com"}); err != nil || n != 2 {
		t.Errorf("take everything back from una: %d %v", n, err)
	}
	got := f.search(t, una)
	if _, ok := got["a2"]; !ok { // still shared with everybody
		t.Error("a2 went for una too, although it is shared with everybody")
	}
	if _, ok := got["b3"]; !ok { // the share of the owner of B is not the owner of A's to take back
		t.Error("the share of b3, made by the owner of B, went")
	}
	if n, err := f.m.UnshareAll(ctx, owner, []string{model.ShareEveryone, ownerC}); err != nil || n != 5 {
		t.Errorf("take back from everybody and carol: %d %v", n, err)
	}
	if counts, mails, err := f.m.ShareCounts(ctx, owner); err != nil || mails != 0 || len(counts) != 0 {
		t.Errorf("after everything was taken back: %+v %d %v", counts, mails, err)
	}
}
