package pg

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

// The shares use the fixture of multi_test.go: A (owner@) is private, B (boss@) shared, C (carol@) private.

func (f *registerFixture) search(t *testing.T, who string) map[string]model.Hit {
	t.Helper()
	out := map[string]model.Hit{}
	for _, sort := range []string{"date", "relevance"} {
		q := ""
		if sort == "relevance" {
			q = "widgets"
		}
		res, err := f.m.Search(context.Background(), model.SearchParams{Query: q, Sort: sort, Limit: 50, Scope: f.scopeOf(t, who), Me: []string{who}})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]model.Hit{}
		for i, e := range entries(f, res.Hits) {
			got[e] = res.Hits[i]
		}
		if res.Total != int64(len(got)) {
			t.Errorf("%s %s: total %d for %d hits", who, sort, res.Total, len(got))
		}
		if sort == "date" {
			out = got
		} else if !slices.Equal(sorted(keysOf(got)), sorted(keysOf(out))) {
			t.Errorf("%s: by relevance %v, by date %v", who, sorted(keysOf(got)), sorted(keysOf(out)))
		}
	}
	return out
}

func keysOf(m map[string]model.Hit) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestASharedMessageIsSeenByThePeopleItIsSharedWithOnly(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	owner := f.scopeOf(t, ownerA)
	if got := sorted(keysOf(f.search(t, una))); !slices.Equal(got, []string{"b1", "b2", "b4"}) {
		t.Fatalf("before any share una sees %v", got)
	}

	// a2 is the owner's alone; shared with una, she sees it, as nobody else does, without the read state of the owner
	n, added, err := f.m.Share(ctx, owner, []int64{f.gid("a2")}, []string{" Una@Example.com "}, "OW01A01")
	if err != nil || n != 1 || added != 1 {
		t.Fatalf("share a2: %d %d %v", n, added, err)
	}
	if n, added, err := f.m.Share(ctx, owner, []int64{f.gid("a2"), f.gid("a2")}, []string{una}, "OW01A01"); err != nil || n != 1 || added != 0 {
		t.Errorf("the same share again: %d %d %v", n, added, err)
	}
	hits := f.search(t, una)
	if got := sorted(keysOf(hits)); !slices.Equal(got, []string{"a2", "b1", "b2", "b4"}) {
		t.Fatalf("una sees %v", got)
	}
	if h := hits["a2"]; !h.Shared || h.Own || h.Unread || h.Mailbox != f.na {
		t.Errorf("a2 for una: %+v", h)
	}
	if h := hits["b2"]; h.Shared {
		t.Errorf("b2 is not shared: %+v", h)
	}
	// b2 is Una's mail of B, which its owner shares with somebody else: for her it is not shared
	if _, _, err := f.m.Share(ctx, f.scopeOf(t, ownerB), []int64{f.gid("b2")}, []string{"x@example.com"}, "BO01B01"); err != nil {
		t.Fatal(err)
	}
	if h := f.search(t, una)["b2"]; h.Shared {
		t.Errorf("b2, shared with somebody else, for una: %+v", h)
	}
	if m, err := f.m.Message(ctx, f.gid("b2"), f.scopeOf(t, una)); err != nil || m.Shared {
		t.Errorf("b2 opened by una: shared %v %v", m.Shared, err)
	}
	for _, who := range []string{ownerB, ownerC, "nobody@example.com"} {
		if _, ok := f.search(t, who)["a2"]; ok {
			t.Errorf("%s sees a2", who)
		}
	}
	m, err := f.m.Message(ctx, f.gid("a2"), f.scopeOf(t, una))
	if err != nil || !m.Shared || m.Own {
		t.Errorf("a2 opened by una: shared %v own %v %v", m.Shared, m.Own, err)
	}
	if _, err := f.m.Message(ctx, f.gid("a2"), f.scopeOf(t, ownerB)); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a2 opened by the owner of B: %v", err)
	}
	// the owner sees which of their mail is shared
	mine := f.search(t, ownerA)
	if !mine["a2"].Shared || mine["a1"].Shared || !mine["a2"].Own {
		t.Errorf("the owner: a2 %+v a1 %+v", mine["a2"], mine["a1"])
	}
	if m, err := f.m.Message(ctx, f.gid("a2"), owner); err != nil || !m.Shared {
		t.Errorf("a2 opened by the owner: %v %v", m.Shared, err)
	}

	// with everybody: a3 is seen by whoever signs in, also somebody whose address matches nothing; the owner of B has the same
	// mail as b4 in their own mailbox, which comes first, and una sees it once, from A (the lower number, she owns neither)
	if _, _, err := f.m.Share(ctx, owner, []int64{f.gid("a3")}, []string{model.ShareEveryone}, "OW01A01"); err != nil {
		t.Fatal(err)
	}
	if got := sorted(keysOf(f.search(t, "nobody@example.com"))); !slices.Equal(got, []string{"a3"}) {
		t.Errorf("nobody sees %v", got)
	}
	if got := sorted(keysOf(f.search(t, una))); !slices.Equal(got, []string{"a2", "a3", "b1", "b2"}) {
		t.Errorf("una sees %v", got)
	}
	if got := sorted(keysOf(f.search(t, ownerB))); !slices.Equal(got, []string{"b1", "b2", "b3", "b4"}) {
		t.Errorf("the owner of B sees %v", got)
	}
	noAddress := model.Scope{Mailboxes: map[int]model.Scope{}}
	for _, n := range []int{f.na, f.nb, f.nc} {
		noAddress.Mailboxes[n] = model.Scope{Shared: model.ShareKeysOf("")}
	}
	if res, err := f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: noAddress}); err != nil || !slices.Equal(entries(f, res.Hits), []string{"a3"}) {
		t.Errorf("an account without an address: %v %v", entries(f, res.Hits), err)
	}
	if n, err := f.m.Count(ctx, f.scopeOf(t, una)); err != nil || n != 4 {
		t.Errorf("count for una: %d %v", n, err)
	}
	folders, err := f.m.Folders(ctx, f.scopeOf(t, una))
	if err != nil || !slices.Equal(folders, []model.FolderCount{{Path: `A\Inbox`, Count: 2}, {Path: `B\Inbox`, Count: 3}}) {
		t.Errorf("folders for una: %v %v", folders, err)
	}

	// the shares of a message and of the owner, for the owner only
	shares, err := f.m.SharesOf(ctx, owner, f.gid("a2"))
	if err != nil || len(shares) != 1 || shares[0].Key != una || shares[0].By != "OW01A01" || shares[0].At.IsZero() {
		t.Errorf("the shares of a2: %+v %v", shares, err)
	}
	if _, err := f.m.SharesOf(ctx, f.scopeOf(t, una), f.gid("a2")); !errors.Is(err, store.ErrOwnerOnly) {
		t.Errorf("the shares of a2 asked by una: %v", err)
	}
	pg10, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Limit: 10})
	list := pg10.Mails
	if err != nil || len(list) != 2 || pg10.Total != 2 || list[0].ID != f.gid("a3") || list[1].ID != f.gid("a2") || list[0].Shares[0].Key != model.ShareEveryone ||
		list[1].Subject != "Owner only widgets" || list[1].Mailbox != f.na {
		t.Errorf("the shared mail of the owner: %+v %v", pg10, err)
	}
	if p, err := f.m.SharedMails(ctx, f.scopeOf(t, una), model.SharedQuery{Limit: 10}); err != nil || len(p.Mails) != 0 || p.Total != 0 {
		t.Errorf("una has shared nothing: %+v %v", p, err)
	}
	if p, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Limit: 1}); err != nil || len(p.Mails) != 1 || p.Mails[0].ID != f.gid("a3") || p.Total != 2 {
		t.Errorf("the limit: %+v %v", p, err)
	}
	if p, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Limit: 1, Offset: 1}); err != nil || len(p.Mails) != 1 || p.Mails[0].ID != f.gid("a2") || p.Total != 2 {
		t.Errorf("the second page: %+v %v", p, err)
	}
	if p, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Limit: 10, Offset: 5}); err != nil || len(p.Mails) != 0 || p.Total != 2 {
		t.Errorf("a page beyond the end: %+v %v", p, err)
	}
	// by key: a2 is shared with una (the list still names every share of it), a3 with everybody
	if p, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Key: " UNA@example.com", Limit: 10}); err != nil || len(p.Mails) != 1 || p.Mails[0].ID != f.gid("a2") || p.Total != 1 {
		t.Errorf("the mail shared with una: %+v %v", p, err)
	}
	if p, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Key: model.ShareEveryone, Limit: 10}); err != nil || len(p.Mails) != 1 || p.Mails[0].ID != f.gid("a3") {
		t.Errorf("the mail shared with everybody: %+v %v", p, err)
	}
	if _, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Key: "no address", Limit: 10}); err == nil {
		t.Error("a key that is no address was taken")
	}
	// by text: the subject or the sender; the characters of a pattern are text
	if p, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Text: "only WIDGETS", Limit: 10}); err != nil || len(p.Mails) != 1 || p.Mails[0].ID != f.gid("a2") {
		t.Errorf("the mail by its subject: %+v %v", p, err)
	}
	if p, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Text: "%", Limit: 10}); err != nil || len(p.Mails) != 0 {
		t.Errorf("a %% matched as a pattern: %+v %v", p, err)
	}
	counts, mails, err := f.m.ShareCounts(ctx, owner)
	if err != nil || mails != 2 || len(counts) != 2 || counts[0] != (model.ShareCount{Key: model.ShareEveryone, Mails: 1}) || counts[1] != (model.ShareCount{Key: una, Mails: 1}) {
		t.Errorf("the counts of the owner: %+v %d %v", counts, mails, err)
	}
	if counts, mails, err := f.m.ShareCounts(ctx, f.scopeOf(t, una)); err != nil || mails != 0 || len(counts) != 0 {
		t.Errorf("the counts of una, who owns nothing that is shared: %+v %d %v", counts, mails, err)
	}
	// what una sees as shared with her: a2 (with her) and a3 (with everybody), each with the shares that are hers only
	withMe, err := f.m.SharedWithMe(ctx, f.scopeOf(t, una), model.SharedQuery{Limit: 10})
	if err != nil || withMe.Total != 2 || len(withMe.Mails) != 2 || withMe.Mails[0].ID != f.gid("a3") || withMe.Mails[1].ID != f.gid("a2") ||
		len(withMe.Mails[0].Shares) != 1 || withMe.Mails[0].Shares[0].Key != model.ShareEveryone || len(withMe.Mails[1].Shares) != 1 || withMe.Mails[1].Shares[0].Key != una {
		t.Errorf("shared with una: %+v %v", withMe, err)
	}
	if p, err := f.m.SharedWithMe(ctx, owner, model.SharedQuery{Limit: 10}); err != nil || p.Total != 0 {
		t.Errorf("the owner's own shares are not shared with them: %+v %v", p, err)
	}

	// taking back: one person (the other one keeps it), then every share
	if _, _, err := f.m.Share(ctx, owner, []int64{f.gid("a2")}, []string{ownerC}, "OW01A01"); err != nil {
		t.Fatal(err)
	}
	if n, err := f.m.Unshare(ctx, owner, []int64{f.gid("a2")}, []string{"UNA@example.com"}); err != nil || n != 1 {
		t.Errorf("unshare a2: %d %v", n, err)
	}
	if _, ok := f.search(t, ownerC)["a2"]; !ok {
		t.Error("taking a2 back from una took it from the owner of C too")
	}
	if n, err := f.m.Unshare(ctx, owner, []int64{f.gid("a3")}, nil); err != nil || n != 1 {
		t.Errorf("unshare a3: %d %v", n, err)
	}
	if got := sorted(keysOf(f.search(t, una))); !slices.Equal(got, []string{"b1", "b2", "b4"}) {
		t.Errorf("after taking back una sees %v", got)
	}
}

func TestOnlyTheOwnerSharesAndARequestIsDoneWholeOrNotAtAll(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	owner := f.scopeOf(t, ownerA)
	for name, c := range map[string]struct {
		scope model.Scope
		ids   []int64
		keys  []string
	}{
		"a message of another mailbox among them": {owner, []int64{f.gid("a3"), f.gid("c1")}, []string{una}},
		"una shares the mail of A":                {f.scopeOf(t, una), []int64{f.gid("a3")}, []string{una}},
		"una shares the mail she is part of":      {f.scopeOf(t, una), []int64{f.gid("b2")}, []string{"x@example.com"}},
		"a mailbox that is not in the register":   {owner, []int64{model.GlobalID(77, 1)}, []string{una}},
		"the id without its mailbox":              {owner, []int64{f.gid("a3") & model.MaxLocalID}, []string{una}},
		"a scope of a page of one mailbox":        {model.AllMail(), []int64{f.gid("a3")}, []string{una}},
	} {
		if _, _, err := f.m.Share(ctx, c.scope, c.ids, c.keys, "x"); !errors.Is(err, store.ErrOwnerOnly) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := f.m.Unshare(ctx, c.scope, c.ids, nil); !errors.Is(err, store.ErrOwnerOnly) {
			t.Errorf("%s (take back): %v", name, err)
		}
	}
	for name, keys := range map[string][]string{
		"no keys":             nil,
		"not an address":      {"una"},
		"two in one":          {"a@example.com,b@example.com"},
		"a NUL byte":          {"x\x00@example.com"},
		"one good, one bad":   {una, "nobody"},
		"the key of nobody":   {""},
		"everybody, twice *s": {"**"},
	} {
		if _, _, err := f.m.Share(ctx, owner, []int64{f.gid("a3")}, keys, "x"); err == nil {
			t.Errorf("%s: shared", name)
		}
	}
	if list, err := f.m.SharedMails(ctx, owner, model.SharedQuery{Limit: 10}); err != nil || len(list.Mails) != 0 || list.Total != 0 {
		t.Errorf("a refused request shared something: %+v %v", list, err)
	}
	// a message that is gone counts as none
	if n, added, err := f.m.Share(ctx, owner, []int64{model.GlobalID(f.na, 999999)}, []string{una}, "x"); err != nil || n != 0 || added != 0 {
		t.Errorf("a message that is not there: %d %d %v", n, added, err)
	}
	// the owner of two mailboxes shares from both in one request
	both := model.Scope{Mailboxes: map[int]model.Scope{f.na: model.AllMail(), f.nc: model.AllMail()}}
	if n, added, err := f.m.Share(ctx, both, []int64{f.gid("a3"), f.gid("c1")}, []string{una, model.ShareEveryone}, "x"); err != nil || n != 2 || added != 4 {
		t.Errorf("from two mailboxes: %d %d %v", n, added, err)
	}
}

func TestAShareGoesWithItsMessage(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxPrivate)
	owner := f.scopeOf(t, ownerA)
	if _, _, err := f.m.Share(ctx, owner, []int64{f.gid("a2")}, []string{una}, "x"); err != nil {
		t.Fatal(err)
	}
	_, id := model.SplitID(f.gid("a2"))
	if err := f.a.Delete(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.a.pool.QueryRow(ctx, f.a.q(`SELECT count(*) FROM {s}.share`)).Scan(&n); err != nil || n != 0 {
		t.Errorf("the share of a deleted message stays: %d %v", n, err)
	}
}

func TestAnIndexWithoutSharesIsShownAndRefusesThem(t *testing.T) {
	ctx := context.Background()
	f := newRegisterFixture(t, model.MailboxShared)
	// C as an older maillens left it: version 5, no table of the shares
	if _, err := f.c.pool.Exec(ctx, f.c.q(`DROP TABLE {s}.share; DELETE FROM {s}.schema_version WHERE version >= 6`)); err != nil {
		t.Fatal(err)
	}
	f.m.Refresh()
	boxes, err := f.m.Mailboxes(ctx)
	if err != nil || len(boxes) != 3 {
		t.Fatalf("%v %v", boxes, err)
	}
	for _, b := range boxes {
		if b.Shares != (b.Number != f.nc) {
			t.Errorf("mailbox %d: shares %v", b.Number, b.Shares)
		}
	}
	if _, _, err := f.m.Share(ctx, f.scopeOf(t, ownerC), []int64{f.gid("c1")}, []string{una}, "x"); !errors.Is(err, ErrSharesUnavailable) {
		t.Errorf("a share in C: %v", err)
	}
	// a scope that still has keys for C (the register changed in between) reads C without them
	sc := f.scopeOf(t, una)
	in := sc.Mailboxes[f.nc]
	in.Shared = model.ShareKeysOf(una)
	sc.Mailboxes[f.nc] = in
	if _, err := f.m.Search(ctx, model.SearchParams{Limit: 50, Scope: sc}); err != nil {
		t.Errorf("search: %v", err)
	}
	if _, err := f.m.Message(ctx, f.gid("c1"), sc); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("c1 through a key: %v", err)
	}
	if m, err := f.m.Message(ctx, f.gid("c1"), f.scopeOf(t, ownerC)); err != nil || m.Shared {
		t.Errorf("c1 for its owner: %v %v", m.Shared, err)
	}
}

func TestTheSharesOfACopyMoveToTheMessageThatKeepsTheMail(t *testing.T) {
	ctx := context.Background()
	d := openIT(t)
	put(t, d, mailIn(boxStore, "keep", reportMID, "Report", time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)),
		mailIn(pstA, "copy", reportMID, "Report", time.Date(2026, 3, 1, 9, 0, 0, 0, time.UTC)))
	finished(t, d, boxStore)
	finished(t, d, pstA)
	keep, cp := idOf(t, d, boxStore, "keep"), idOf(t, d, pstA, "copy")
	for _, s := range []struct {
		id  int64
		key string
	}{{cp, una}, {cp, "*"}, {keep, "*"}} {
		if _, err := d.pool.Exec(ctx, d.q(`INSERT INTO {s}.share (message_id, grantee, shared_by) VALUES ($1, $2, 'x')`), s.id, s.key); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := d.Duplicates(ctx, true, nil)
	if err != nil || rep.Removed != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	rows, err := d.pool.Query(ctx, d.q(`SELECT message_id, grantee FROM {s}.share ORDER BY grantee`))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var id int64
		var k string
		if err := rows.Scan(&id, &k); err != nil {
			t.Fatal(err)
		}
		if id != keep {
			t.Errorf("a share of %d is left", id)
		}
		got = append(got, k)
	}
	rows.Close()
	if !slices.Equal(got, []string{"*", una}) {
		t.Errorf("the shares of the mail: %v", got)
	}
}
