package pg

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

// The register tests use the scratch PostgreSQL of MAILLENS_TEST_PG: three indexes (maillens_it = A, maillens_it_b = B,
// maillens_it_c = C) and the register, all dropped before and after.
//
//   - A belongs to owner@example.com, B to boss@example.com, C to carol@example.com.
//   - B is shared, C is private; A is registered private and made shared in some tests.
//   - a1 (A) and b1 (B) are the same mail (one Message-ID), which owner, una and boss are part of in both.
//   - a3 (A) and b4 (B) are the same mail too, but una is only part of the copy in B.
const (
	schemaB = "maillens_it_b"
	schemaC = "maillens_it_c"
	ownerA  = "owner@example.com"
	ownerB  = "boss@example.com"
	ownerC  = "carol@example.com"
	una     = "una@example.com"
)

func dropRegister(t *testing.T, d *DB) {
	t.Helper()
	drop := func() { _, _ = d.pool.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+RegistrySchema+` CASCADE`) }
	drop()
	t.Cleanup(drop)
}

func register(t *testing.T, d *DB, owner, mode string) model.Mailbox {
	t.Helper()
	b, err := d.Register(context.Background(), Registration{Name: "Box " + d.schema, OwnerEmail: owner, Mode: mode, AttachmentsDir: `\\files\` + d.schema, Host: "pc", Version: "9.9.9"})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRegisterKeepsTheNumberAndTheModeOfAMailbox(t *testing.T) {
	ctx := context.Background()
	a := openIT(t)
	dropRegister(t, a)
	if boxes, err := a.RegisteredMailboxes(ctx); err != nil || boxes != nil {
		t.Fatalf("without a register: %v %v", boxes, err)
	}
	first := register(t, a, ownerA, model.MailboxPrivate)
	for i := 0; i < 3; i++ { // every start registers again: the same number, and no number of the identity is used up
		again, err := a.Register(ctx, Registration{Name: "Renamed", OwnerEmail: "new@example.com", Mode: model.MailboxShared, AttachmentsDir: `D:\att`, Host: "other", Version: "9.9.10"})
		if err != nil {
			t.Fatal(err)
		}
		if again.Number != first.Number || again.Mode != model.MailboxPrivate || again.Name != "Renamed" || again.OwnerEmail != "new@example.com" || again.AttachmentsDir != `D:\att` || again.Version != "9.9.10" {
			t.Fatalf("registered again: %+v (first %+v)", again, first)
		}
	}
	b := openCopyTarget(t, schemaB)
	if err := b.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if nb := register(t, b, ownerB, model.MailboxShared); nb.Number != first.Number+1 || nb.Mode != model.MailboxShared {
		t.Errorf("the second mailbox got %+v", nb)
	}
	if err := a.SetMailboxMode(ctx, first.Number, model.MailboxShared, " OW01A01 "); err != nil {
		t.Fatal(err)
	}
	boxes, _ := a.RegisteredMailboxes(ctx)
	if len(boxes) != 2 || boxes[0].Mode != model.MailboxShared || boxes[0].ModeBy != "OW01A01" || boxes[0].ModeAt.IsZero() {
		t.Errorf("after the change: %+v", boxes)
	}
	if again := register(t, a, ownerA, model.MailboxPrivate); again.Mode != model.MailboxShared {
		t.Errorf("a start set the mode back: %+v", again)
	}
	if err := a.SetMailboxMode(ctx, 999, model.MailboxShared, "x"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown mailbox: %v", err)
	}
	if err := a.SetMailboxMode(ctx, first.Number, "public", "x"); err == nil {
		t.Error("a mode that does not exist is accepted")
	}
	if _, err := a.Register(ctx, Registration{Mode: "public"}); err == nil {
		t.Error("a registration with a mode that does not exist is accepted")
	}
}

type registerFixture struct {
	a, b, c    *DB
	m          *Multi
	na, nb, nc int
	ids        map[string]int64 // the global id of every message by its entry id
}

func (f *registerFixture) gid(entry string) int64 { return f.ids[entry] }

func mail(entry, folder, subject, msgID string, people []string, received time.Time) model.Message {
	m := msg(entry, folder, subject, "text of "+entry+" about widgets", received)
	m.InternetMessageID = msgID
	m.SenderEmail = people[0]
	m.SenderName = "Sender " + entry
	return m
}

// newRegisterFixture makes the three indexes, their mail and the register; the Multi is that of A.
func newRegisterFixture(t *testing.T, modeA string) *registerFixture {
	t.Helper()
	ctx := context.Background()
	f := &registerFixture{a: openIT(t), ids: map[string]int64{}}
	dropRegister(t, f.a)
	f.b, f.c = openCopyTarget(t, schemaB), openCopyTarget(t, schemaC)
	for _, d := range []*DB{f.b, f.c} {
		if err := d.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	type row struct {
		db     *DB
		m      model.Message
		people []string
		unread bool
	}
	rows := []row{
		{f.a, mail("a1", `A\Inbox`, "Quarterly widgets", "<dup@example.com>", []string{ownerA, una}, day(11, 1)), []string{ownerA, una, ownerB}, true},
		{f.a, mail("a3", `A\Inbox`, "Widgets copied", "<dup3@example.com>", []string{ownerA}, day(11, 6)), []string{ownerA}, false},
		{f.b, mail("b4", `B\Inbox`, "Widgets copied", "<dup3@example.com>", []string{ownerB, una}, day(11, 6)), []string{ownerB, una}, false},
		{f.a, mail("a2", `A\Inbox`, "Owner only widgets", "<a2@example.com>", []string{ownerA}, day(11, 2)), []string{ownerA}, true},
		{f.b, mail("b1", `B\Inbox`, "Quarterly widgets", "<dup@example.com>", []string{ownerB, una, ownerA}, day(11, 1)), []string{ownerB, una, ownerA}, true},
		{f.b, mail("b2", `B\Inbox`, "Widgets for una", "<b2@example.com>", []string{ownerB, una}, day(11, 3)), []string{ownerB, una}, true},
		{f.b, mail("b3", `B\Inbox`, "Widgets for nobody", "", []string{ownerB}, day(11, 4)), []string{ownerB}, false},
		{f.c, mail("c1", `C\Inbox`, "Private widgets", "<c1@example.com>", []string{ownerC, una, ownerA}, day(11, 5)), []string{ownerC, una, ownerA}, true},
	}
	for _, r := range rows {
		if err := r.db.Upsert(ctx, []model.Message{r.m}); err != nil {
			t.Fatal(err)
		}
		if _, err := r.db.pool.Exec(ctx, r.db.q(`UPDATE {s}.message SET people = $2, unread = $3 WHERE entry_id = $1`), r.m.EntryID, r.people, r.unread); err != nil {
			t.Fatal(err)
		}
	}
	// a gap, so that the ids of the indexes differ
	if err := f.b.Upsert(ctx, []model.Message{msg("bx", `B\Inbox`, "gone", "gone", day(1, 1))}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.pool.Exec(ctx, f.b.q(`DELETE FROM {s}.message WHERE entry_id = 'bx'`)); err != nil {
		t.Fatal(err)
	}
	f.na = register(t, f.a, ownerA, modeA).Number
	f.nb = register(t, f.b, ownerB, model.MailboxShared).Number
	f.nc = register(t, f.c, ownerC, model.MailboxPrivate).Number
	for _, x := range []struct {
		db *DB
		n  int
	}{{f.a, f.na}, {f.b, f.nb}, {f.c, f.nc}} {
		rows, err := x.db.pool.Query(ctx, x.db.q(`SELECT entry_id, id FROM {s}.message`))
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var e string
			var id int64
			if err := rows.Scan(&e, &id); err != nil {
				t.Fatal(err)
			}
			f.ids[e] = model.GlobalID(x.n, id)
		}
		rows.Close()
	}
	f.m = NewMulti(f.a, f.na)
	return f
}

// scopeOf is what access.Resolver makes of a person and the register (repeated here: the store must not import access).
func (f *registerFixture) scopeOf(t *testing.T, email string) model.Scope {
	t.Helper()
	boxes, err := f.m.Mailboxes(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sc := model.Scope{Mailboxes: map[int]model.Scope{}}
	for _, b := range boxes {
		var in model.Scope
		switch {
		case b.OwnerEmail == email:
			sc.Mailboxes[b.Number] = model.AllMail()
			continue
		case b.Mode == model.MailboxShared:
			in = model.MailOf(email)
		}
		if b.Shares {
			in.Shared = model.ShareKeysOf(email)
		}
		in.Whole = b.HasReader(email)
		sc.Mailboxes[b.Number] = in
	}
	return sc
}

func entries(f *registerFixture, hits []model.Hit) []string {
	byID := map[int64]string{}
	for e, id := range f.ids {
		byID[id] = e
	}
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = byID[h.ID]
	}
	return out
}

func sorted(s []string) []string { s = slices.Clone(s); sort.Strings(s); return s }

func TestMultiShowsEachPersonTheirMailOfEveryMailbox(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)

	for _, c := range []struct {
		who   string
		want  []string
		query string
	}{
		// the owner of A: all of A; of shared B what they are part of, without b1 (the same mail as a1, which is theirs); none of private C
		{ownerA, []string{"a1", "a2", "a3"}, ""},
		// una: nothing of private A, so b1 is shown from B; b2, b4; none of C
		{una, []string{"b1", "b2", "b4"}, ""},
		// the owner of B: all of B; nothing of private A and C
		{ownerB, []string{"b1", "b2", "b3", "b4"}, ""},
		{ownerC, []string{"c1"}, ""},
		{"nobody@example.com", []string{}, ""},
		{una, []string{"b1", "b2", "b4"}, "widgets"},
	} {
		for _, sort := range []string{"date", "relevance"} {
			res, err := f.m.Search(ctx, model.SearchParams{Query: c.query, Sort: sort, Limit: 50, Scope: f.scopeOf(t, c.who), Me: []string{c.who}})
			if err != nil {
				t.Fatal(err)
			}
			if got := entries(f, res.Hits); !slices.Equal(sorted(got), sorted(c.want)) || res.Total != int64(len(c.want)) {
				t.Errorf("%s %q %s: %v (total %d), want %v", c.who, c.query, sort, got, res.Total, c.want)
			}
		}
	}

	// once A is shared, una sees a1 there and b1 is the same mail: A comes first (by number, as una owns neither)
	if err := f.m.SetMode(ctx, f.na, model.MailboxShared, "OW01A01"); err != nil {
		t.Fatal(err)
	}
	// b4 stays: its copy a3 in A is not una's, so it hides nothing from her
	res, _ := f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: f.scopeOf(t, una), Me: []string{una}})
	if got := entries(f, res.Hits); !slices.Equal(sorted(got), []string{"a1", "b2", "b4"}) {
		t.Errorf("una with A shared: %v", got)
	}
	// and the owner of B, who is part of a1 of A too, sees b1 from their own mailbox, which comes first
	res, _ = f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: f.scopeOf(t, ownerB), Me: []string{ownerB}})
	if got := entries(f, res.Hits); !slices.Equal(sorted(got), []string{"b1", "b2", "b3", "b4"}) {
		t.Errorf("the owner of B with A shared: %v", got)
	}
	if n, err := f.m.Count(ctx, f.scopeOf(t, una)); err != nil || n != 3 {
		t.Errorf("count for una: %d %v", n, err)
	}
}

func TestMultiTellsTheReadStateOnlyToTheOwner(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxShared)
	owner := f.scopeOf(t, ownerA)
	res, err := f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: owner, Me: []string{ownerA}})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range res.Hits {
		mine := h.Mailbox == f.na
		if h.Own != mine || (h.Unread && !mine) {
			t.Errorf("%v: own %v unread %v", entries(f, []model.Hit{h}), h.Own, h.Unread)
		}
	}
	// una owns none of the mailboxes: a1 and b2 are unread, and she is not told
	res, _ = f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: f.scopeOf(t, una), Me: []string{una}})
	if len(res.Hits) != 3 {
		t.Errorf("una sees %v", entries(f, res.Hits))
	}
	for _, h := range res.Hits {
		if h.Own || h.Unread {
			t.Errorf("%v for una: own %v unread %v", entries(f, []model.Hit{h}), h.Own, h.Unread)
		}
	}
	// only unread mail: the mail the person owns, never the unread mail of a mailbox of somebody else
	res, _ = f.m.Search(ctx, model.SearchParams{Unread: true, Limit: 50, Scope: f.scopeOf(t, una), Me: []string{una}})
	if len(res.Hits) != 0 {
		t.Errorf("una learns the read state of mail of others: %v", entries(f, res.Hits))
	}
	res, _ = f.m.Search(ctx, model.SearchParams{Unread: true, Limit: 50, Scope: owner})
	if got := entries(f, res.Hits); !slices.Equal(sorted(got), []string{"a1", "a2"}) { // a3 is read
		t.Errorf("unread of the owner of A: %v", got)
	}
	m, err := f.m.Message(ctx, f.gid("b2"), f.scopeOf(t, una))
	if err != nil || m.Own || m.Mailbox != f.nb || m.ID != f.gid("b2") {
		t.Errorf("b2 for una: %+v %v", m, err)
	}
	m, err = f.m.Message(ctx, f.gid("a2"), owner)
	if err != nil || !m.Own || m.Mailbox != f.na {
		t.Errorf("a2 for the owner: own %v mailbox %d %v", m.Own, m.Mailbox, err)
	}
}

func TestMultiFindsAMessageOnlyInsideTheScope(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	unaScope := f.scopeOf(t, una)
	for _, c := range []struct {
		name  string
		id    int64
		scope model.Scope
	}{
		{"a message of a private mailbox", f.gid("c1"), unaScope},
		{"a message of a shared mailbox that is not hers", f.gid("b3"), unaScope},
		{"a mailbox that is not in the register", model.GlobalID(77, 1), unaScope},
		{"the id without the mailbox", f.gid("b2") & model.MaxLocalID, unaScope},
		{"a scope without mailboxes", f.gid("b2"), model.MailOf(una)},
		{"all mail of a page of one mailbox", f.gid("b2"), model.AllMail()},
	} {
		if _, err := f.m.Message(ctx, c.id, c.scope); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := f.m.MessageHTML(ctx, c.id, c.scope); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s (html): %v", c.name, err)
		}
		if refs, err := f.m.MessageAttachments(ctx, c.id, c.scope); err != nil || len(refs) != 0 {
			t.Errorf("%s (attachments): %v %v", c.name, refs, err)
		}
	}
	if res, err := f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: model.AllMail()}); err != nil || len(res.Hits) != 0 {
		t.Errorf("a scope without mailboxes finds %d", len(res.Hits))
	}
	if n, err := f.m.Count(ctx, model.AllMail()); err != nil || n != 0 {
		t.Errorf("a scope without mailboxes counts %d", n)
	}
	if _, err := f.m.Message(ctx, f.gid("b2"), unaScope); err != nil {
		t.Errorf("b2 is una's: %v", err)
	}
}

func TestMultiStatusIsForTheOwnerOfAMailbox(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	if _, err := f.m.Status(ctx, f.scopeOf(t, una)); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("una: %v", err)
	}
	st, err := f.m.Status(ctx, f.scopeOf(t, ownerA))
	if err != nil || st.Number != f.na || st.Messages != 3 {
		t.Errorf("the owner of A: %+v %v", st, err)
	}
	st, err = f.m.Status(ctx, f.scopeOf(t, ownerB))
	if err != nil || st.Number != f.nb || st.Messages != 4 {
		t.Errorf("the owner of B: %+v %v", st, err)
	}
	// somebody who owns two mailboxes sees the one of this process
	both := model.Scope{Mailboxes: map[int]model.Scope{f.nb: model.AllMail(), f.na: model.AllMail()}}
	if st, err := f.m.Status(ctx, both); err != nil || st.Number != f.na {
		t.Errorf("the owner of A and B: %d %v", st.Number, err)
	}
	// also when the mailbox of this process has the higher number
	if st, err := NewMulti(f.b, f.nb).Status(ctx, both); err != nil || st.Number != f.nb {
		t.Errorf("the owner of A and B on the page of B: %d %v", st.Number, err)
	}
}

func TestMultiFoldersAndPagesAcrossMailboxes(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxShared)
	sc := f.scopeOf(t, ownerA) // all of A, b1 and c... nothing of private C; b1 is a1
	folders, err := f.m.Folders(ctx, sc)
	if err != nil {
		t.Fatal(err)
	}
	want := []model.FolderCount{{Path: `A\Inbox`, Count: 3}, {Path: `B\Inbox`, Count: 1}}
	if !slices.Equal(folders, want) {
		t.Errorf("folders %v", folders)
	}
	// una sees a1 (A is shared), b2, b4: three pages of one, by date and by relevance, and the total from a count
	for _, sort := range []string{"date", "relevance"} {
		var seen []string
		for page := 0; page < 4; page++ {
			res, err := f.m.Search(ctx, model.SearchParams{Query: "widgets", Sort: sort, Limit: 1, Offset: page, Scope: f.scopeOf(t, una), Me: []string{una}})
			if err != nil {
				t.Fatal(err)
			}
			if res.Total != 3 || res.HasMore != (page < 2) {
				t.Errorf("%s page %d: total %d more %v", sort, page, res.Total, res.HasMore)
			}
			seen = append(seen, entries(f, res.Hits)...)
		}
		if !slices.Equal(sorted(seen), []string{"a1", "b2", "b4"}) {
			t.Errorf("%s pages: %v", sort, seen)
		}
	}
	// what the person is in each message is told across the mailboxes too
	res, _ := f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: f.scopeOf(t, una), Me: []string{una}})
	for _, h := range res.Hits {
		if h.Role != model.RoleNamed && h.Role != model.RoleSender {
			t.Errorf("role of %v: %q", entries(f, []model.Hit{h}), h.Role)
		}
	}
}

func TestMultiLeavesAnOldIndexOffThePage(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxShared)
	old := openCopyTarget(t, "maillens_it_old")
	if _, err := old.pool.Exec(ctx, `CREATE SCHEMA maillens_it_old; CREATE TABLE maillens_it_old.schema_version (version int); INSERT INTO maillens_it_old.schema_version VALUES (4)`); err != nil {
		t.Fatal(err)
	}
	register(t, old, "old@example.com", model.MailboxShared)
	f.m.Refresh()
	boxes, err := f.m.Mailboxes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(boxes) != 3 {
		t.Errorf("the page shows %v", boxes)
	}
	// and a search does not trip over it
	if _, err := f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: f.scopeOf(t, "old@example.com")}); err != nil {
		t.Error(err)
	}
	// the log names it once, not at every look into the register
	var buf bytes.Buffer
	home, err := OpenDSN(ctx, os.Getenv("MAILLENS_TEST_PG"), itSchema, 5000, slog.New(slog.NewTextHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer home.Close()
	m := NewMulti(home, f.na)
	for i := 0; i < 3; i++ {
		m.Refresh()
		if _, err := m.Mailboxes(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(buf.String(), "left off the page"); n != 1 {
		t.Errorf("the log names the old index %d times:\n%s", n, buf.String())
	}
}
