package pg

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"maillens/internal/model"
	"maillens/internal/store"
)

// These tests need the scratch PostgreSQL of MAILLENS_TEST_PG (see pg_integration_test.go).

const (
	noticeHook  = "unread_notify"
	noticeInbox = `box\Inbox`
)

// noticeMsg is a message of the mailbox of the tests: unread (or not), in a folder, received at a time.
func noticeMsg(entry, folder, storeKey string, received time.Time, unread bool) model.Message {
	m := msg(entry, folder, "Subject "+entry, "Body of "+entry+" and some more text after the start", received)
	m.StoreKey, m.Unread = storeKey, unread
	m.SenderName, m.SenderEmail = "Jane Doe", "jane@example.com"
	return m
}

func noticeIDs(t *testing.T, d *DB, entries ...string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, e := range entries {
		var id int64
		if err := d.pool.QueryRow(context.Background(), d.q(`SELECT id FROM {s}.message WHERE entry_id = $1`), e).Scan(&id); err != nil {
			t.Fatalf("%s: %v", e, err)
		}
		out[e] = id
	}
	return out
}

func noticeSubjects(mails []model.NoticeMail) string {
	var s []string
	for _, m := range mails {
		s = append(s, strings.TrimPrefix(m.Subject, "Subject "))
	}
	return strings.Join(s, " ")
}

func noticeQuery(now time.Time) model.NoticeQuery {
	return model.NoticeQuery{
		Hook: noticeHook, StoreKey: testStore, FolderPath: noticeInbox,
		ReceivedBefore: now.Add(-10 * time.Minute), ReceivedAfter: now.Add(-60 * time.Minute), BodyChars: 20, Limit: 20,
	}
}

func TestUnreadDueReturnsTheUnreadMailOfOneFolderInTheWindowOldestFirst(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	ago := func(dur time.Duration) time.Time { return now.Add(-dur) }
	null := noticeMsg("I", noticeInbox, testStore, time.Time{}, true) // no time of delivery
	if err := d.Upsert(ctx, []model.Message{
		noticeMsg("A", noticeInbox, testStore, ago(15*time.Minute), true),
		noticeMsg("B", noticeInbox, testStore, ago(10*time.Minute), true),             // exactly as old as the wait: in
		noticeMsg("C", noticeInbox, testStore, ago(10*time.Minute-time.Second), true), // a second too young
		noticeMsg("D", noticeInbox, testStore, ago(60*time.Minute), true),             // exactly as old as the longest age: out
		noticeMsg("E", noticeInbox, testStore, ago(60*time.Minute-time.Second), true), // a second inside
		noticeMsg("F", noticeInbox, testStore, ago(20*time.Minute), false),            // read
		noticeMsg("G", `box\Inbox\Sub`, testStore, ago(20*time.Minute), true),         // another folder
		noticeMsg("H", noticeInbox, "pst:x", ago(20*time.Minute), true),               // another store
		noticeMsg("J", `box\inbox`, testStore, ago(20*time.Minute), true),             // the path is matched as it is
		noticeMsg("K", noticeInbox, testStore, ago(30*time.Minute), true),
		null,
	}); err != nil {
		t.Fatal(err)
	}
	q := noticeQuery(now)

	got, err := d.UnreadDue(ctx, model.AllMail(), q)
	if err != nil {
		t.Fatal(err)
	}
	if s := noticeSubjects(got); s != "E K A B" {
		t.Errorf("unread mail of the Inbox of the mailbox that is between 10 and 60 minutes old, oldest first: %q", s)
	}
	m := got[0]
	if m.StoreKey != testStore || m.EntryID != "E" || m.SenderName != "Jane Doe" || m.SenderEmail != "jane@example.com" || !m.ReceivedAt.Equal(ago(60*time.Minute-time.Second)) || m.ID == 0 {
		t.Errorf("%+v", m)
	}
	if m.Excerpt != "Body of E and some m" {
		t.Errorf("the first 20 characters of the text: %q", m.Excerpt)
	}

	q.Limit = 2
	if got, _ := d.UnreadDue(ctx, model.AllMail(), q); noticeSubjects(got) != "E K" {
		t.Errorf("a limit keeps the oldest: %q", noticeSubjects(got))
	}
	q.Limit, q.BodyChars = 20, 0
	if got, _ := d.UnreadDue(ctx, model.AllMail(), q); len(got) != 4 || got[0].Excerpt != "" {
		t.Errorf("0 characters of the text is none of it: %+v", got)
	}
	q.BodyChars = -5
	if got, err := d.UnreadDue(ctx, model.AllMail(), q); err != nil || len(got) != 4 || got[0].Excerpt != "" {
		t.Errorf("a negative number is none: %v %+v", err, got)
	}
	q.BodyChars, q.Limit = 20, 0
	if got, err := d.UnreadDue(ctx, model.AllMail(), q); err != nil || len(got) != 1 {
		t.Errorf("a limit below one is one: %v %d", err, len(got))
	}
}

func TestUnreadDueReadsOnlyTheStartOfTheTextAndCountsCharactersNotBytes(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	m := noticeMsg("A", noticeInbox, testStore, now.Add(-15*time.Minute), true)
	m.Body = "你好世界你好世界" + strings.Repeat("x", 100000)
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	q := noticeQuery(now)
	q.BodyChars = 3
	got, err := d.UnreadDue(ctx, model.AllMail(), q)
	if err != nil || len(got) != 1 || got[0].Excerpt != "你好世" {
		t.Errorf("%v %+v", err, got)
	}
}

func TestUnreadDueIsForTheOwnerOnly(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if err := d.Upsert(ctx, []model.Message{noticeMsg("A", noticeInbox, testStore, now.Add(-15*time.Minute), true)}); err != nil {
		t.Fatal(err)
	}
	for name, scope := range map[string]model.Scope{
		"a person":              model.MailOf("jane@example.com"),
		"a person without mail": model.MailOf("-"),
		"the zero scope":        {},
	} {
		got, err := d.UnreadDue(ctx, scope, noticeQuery(now))
		if !errors.Is(err, store.ErrOwnerOnly) || got != nil {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	if got, err := d.UnreadDue(ctx, model.AllMail(), noticeQuery(now)); err != nil || len(got) != 1 {
		t.Errorf("the owner: %v %v", got, err)
	}
}

func TestADecisionTakesAMessageOutOfTheQueryOfItsHookOnly(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if err := d.Upsert(ctx, []model.Message{
		noticeMsg("A", noticeInbox, testStore, now.Add(-15*time.Minute), true),
		noticeMsg("B", noticeInbox, testStore, now.Add(-16*time.Minute), true),
		noticeMsg("C", noticeInbox, testStore, now.Add(-17*time.Minute), true),
	}); err != nil {
		t.Fatal(err)
	}
	id := noticeIDs(t, d, "A", "B", "C")
	if err := d.SaveNotices(ctx, noticeHook, model.NoticeRead, []int64{id["A"]}); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveNotices(ctx, noticeHook, model.NoticeSent, []int64{id["B"]}); err != nil {
		t.Fatal(err)
	}
	got, _ := d.UnreadDue(ctx, model.AllMail(), noticeQuery(now))
	if noticeSubjects(got) != "C" {
		t.Errorf("a message with an outcome is never asked about again: %q", noticeSubjects(got))
	}
	other := noticeQuery(now)
	other.Hook = "another_hook"
	if got, _ := d.UnreadDue(ctx, model.AllMail(), other); noticeSubjects(got) != "C B A" {
		t.Errorf("what one hook decided is not what another one decided: %q", noticeSubjects(got))
	}
}

func TestSaveNoticesRecordsOutcomesAndKeepsTheFirstOne(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if err := d.Upsert(ctx, []model.Message{
		noticeMsg("A", noticeInbox, testStore, now.Add(-15*time.Minute), true),
		noticeMsg("B", noticeInbox, testStore, now.Add(-16*time.Minute), true),
		noticeMsg("C", noticeInbox, testStore, now.Add(-17*time.Minute), true),
	}); err != nil {
		t.Fatal(err)
	}
	id := noticeIDs(t, d, "A", "B", "C")
	outcome := func(msgID int64) (o string, batch *int64, found bool) {
		err := d.pool.QueryRow(ctx, d.q(`SELECT outcome, batch FROM {s}.hook_notice WHERE hook = $1 AND message_id = $2`), noticeHook, msgID).Scan(&o, &batch)
		return o, batch, err == nil
	}

	if err := d.SaveNotices(ctx, noticeHook, model.NoticeRead, nil); err != nil {
		t.Errorf("nothing to record is no error: %v", err)
	}
	if err := d.SaveNotices(ctx, noticeHook, "maybe", []int64{id["A"]}); err == nil || !strings.Contains(err.Error(), "maybe") {
		t.Errorf("an outcome that is none: %v", err)
	}
	if _, _, found := outcome(id["A"]); found {
		t.Error("nothing was recorded for an outcome that is none")
	}
	// a message that is gone from the index is left out, the others are recorded
	if err := d.SaveNotices(ctx, noticeHook, model.NoticeGone, []int64{id["A"], 999999}); err != nil {
		t.Fatal(err)
	}
	if o, b, found := outcome(id["A"]); !found || o != model.NoticeGone || b != nil {
		t.Errorf("%q %v %v", o, b, found)
	}
	if _, _, found := outcome(999999); found {
		t.Error("a message that does not exist has no outcome")
	}
	// the first decision stays
	if err := d.SaveNotices(ctx, noticeHook, model.NoticeSent, []int64{id["A"]}); err != nil {
		t.Fatal(err)
	}
	if o, b, _ := outcome(id["A"]); o != model.NoticeGone || b != nil {
		t.Errorf("a decision is not changed by a later one: %q %v", o, b)
	}
	// the messages of one notice share its number, another notice has its own
	if err := d.SaveNotices(ctx, noticeHook, model.NoticeSent, []int64{id["B"], id["C"]}); err != nil {
		t.Fatal(err)
	}
	_, b1, _ := outcome(id["B"])
	_, b2, _ := outcome(id["C"])
	if b1 == nil || b2 == nil || *b1 != *b2 {
		t.Errorf("one notice, one number: %v %v", b1, b2)
	}
	for _, o := range []string{model.NoticeSkipped, model.NoticeFailed, model.NoticeRead} {
		if err := d.SaveNotices(ctx, noticeHook, o, []int64{id["A"]}); err != nil {
			t.Errorf("%s: %v", o, err)
		}
	}
}

func TestTheNoticesOfTheLastHourAreCountedByTheirNumber(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var entries []model.Message
	for _, e := range []string{"A", "B", "C", "D", "E"} {
		entries = append(entries, noticeMsg(e, noticeInbox, testStore, now.Add(-15*time.Minute), true))
	}
	if err := d.Upsert(ctx, entries); err != nil {
		t.Fatal(err)
	}
	id := noticeIDs(t, d, "A", "B", "C", "D", "E")
	save := func(hook, outcome string, ids ...int64) {
		t.Helper()
		if err := d.SaveNotices(ctx, hook, outcome, ids); err != nil {
			t.Fatal(err)
		}
	}
	count := func(hook string, since time.Time) int {
		t.Helper()
		n, err := d.NoticesSent(ctx, hook, since)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	hourAgo := time.Now().Add(-time.Hour)

	if count(noticeHook, hourAgo) != 0 {
		t.Fatal("none yet")
	}
	save(noticeHook, model.NoticeSent, id["A"], id["B"]) // one notice about two mails
	save(noticeHook, model.NoticeSent, id["C"])          // another
	save(noticeHook, model.NoticeRead, id["D"])          // not a notice
	save("another_hook", model.NoticeSent, id["E"])      // not this hook's
	if n := count(noticeHook, hourAgo); n != 2 {
		t.Errorf("two notices, not three mails, not five: %d", n)
	}
	if n := count("another_hook", hourAgo); n != 1 {
		t.Errorf("%d", n)
	}
	if n := count(noticeHook, time.Now().Add(time.Minute)); n != 0 {
		t.Errorf("none since a minute from now: %d", n)
	}
	// a notice of two hours ago is not one of the last hour
	if _, err := d.pool.Exec(ctx, d.q(`UPDATE {s}.hook_notice SET decided_at = now() - interval '2 hours' WHERE message_id = $1`), id["C"]); err != nil {
		t.Fatal(err)
	}
	if n := count(noticeHook, hourAgo); n != 1 {
		t.Errorf("%d", n)
	}
}

func TestADecisionGoesWithItsMessage(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if err := d.Upsert(ctx, []model.Message{noticeMsg("A", noticeInbox, testStore, now.Add(-15*time.Minute), true)}); err != nil {
		t.Fatal(err)
	}
	id := noticeIDs(t, d, "A")["A"]
	if err := d.SaveNotices(ctx, noticeHook, model.NoticeSent, []int64{id}); err != nil {
		t.Fatal(err)
	}
	if err := d.Delete(ctx, []int64{id}); err != nil {
		t.Fatalf("a message that a notice was about can be removed from the index: %v", err)
	}
	var n int
	if err := d.pool.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.hook_notice`)).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d decisions are left: %v", n, err)
	}
}

func TestTheLockOfAHookKeepsTwoProcessesApart(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	release, err := d.LockNotices(ctx, noticeHook)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.LockNotices(ctx, noticeHook); !errors.Is(err, store.ErrLocked) {
		t.Errorf("the second one must be refused: %v", err)
	}
	other, err := d.LockNotices(ctx, "another_hook")
	if err != nil {
		t.Errorf("another hook has its own lock: %v", err)
	} else {
		other()
	}
	if unlock, err := d.Lock(ctx); err != nil {
		t.Errorf("a notice does not hold up a sync: %v", err)
	} else {
		unlock()
	}
	release()
	again, err := d.LockNotices(ctx, noticeHook)
	if err != nil {
		t.Fatalf("it is free again: %v", err)
	}
	again()

	// A lock of a session may be taken again by the same session, so a release that left it behind would not show above (the
	// pool hands back the connection that holds it). Every other session sees it: try it from three connections at once.
	var conns []*pgxpool.Conn
	for range 3 {
		c, err := d.pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
	}
	defer func() {
		for _, c := range conns {
			c.Release()
		}
	}()
	key := itSchema + "/hook/" + noticeHook
	for i, c := range conns {
		var ok bool
		if err := c.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, key).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Errorf("connection %d cannot take the lock after the release: it was left held by the one that released it", i)
			continue
		}
		if _, err := c.Exec(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, key); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheTablesOfTheNoticesAreThere(t *testing.T) {
	d := openIT(t)
	for _, name := range []string{"hook_notice", "hook_notice_batch_seq", "hook_notice_sent_idx"} {
		var reg *string
		if err := d.pool.QueryRow(context.Background(), `SELECT to_regclass($1)::text`, `"`+itSchema+`".`+name).Scan(&reg); err != nil || reg == nil {
			t.Errorf("%s: %v %v", name, reg, err)
		}
	}
	if LatestSchemaVersion() < 5 {
		t.Errorf("the tables came with migration 5, the latest is %d", LatestSchemaVersion())
	}
}

// A database of version 4 is what 0.2.0 leaves behind. Migration 5 only adds what the notice needs: the mail that is there
// stays as it was, nothing is scanned again (the watermarks stay, unlike after migration 4), and the notice can work on the
// mail at once.
func TestMigrationFiveAddsTheNoticeTablesAndChangesNothingThatIsThere(t *testing.T) {
	d := openITAt(t, 4)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if _, err := d.pool.Exec(ctx, d.q(`INSERT INTO {s}.message (store_key, entry_id, folder_path, subject, sender_email, received_at, unread, body) VALUES
		('mailbox:test', 'A', 'box\Inbox', 'one', 'jane@example.com', $1, true, 'text of one'),
		('mailbox:test', 'B', 'box\Inbox', 'two', 'jane@example.com', $1, false, 'text of two')`), now.Add(-15*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, d.q(`INSERT INTO {s}.scan_state (store_key, folder_path, watermark, item_count, indexed_count, last_full_at)
		VALUES ('mailbox:test', 'box\Inbox', now(), 2, 2, now())`)); err != nil {
		t.Fatal(err)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := d.SchemaVersion(ctx); err != nil || v != LatestSchemaVersion() || v < 5 {
		t.Fatalf("version %d %v", v, err)
	}
	if n := countWhere(t, d, `true`); n != 2 {
		t.Errorf("%d messages", n)
	}
	if n := countWhere(t, d, `unread AND entry_id = 'A' AND body = 'text of one' AND subject = 'one'`); n != 1 {
		t.Errorf("a message is as it was: %d", n)
	}
	states, err := d.ScanStates(ctx, "mailbox:test")
	if err != nil || len(states) != 1 || states[`box\Inbox`].Watermark.IsZero() || states[`box\Inbox`].LastFullAt.IsZero() {
		t.Errorf("nothing is scanned again after migration 5: %+v %v", states, err)
	}
	var decisions int
	if err := d.pool.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.hook_notice`)).Scan(&decisions); err != nil || decisions != 0 {
		t.Errorf("no decision yet: %d %v", decisions, err)
	}
	due, err := d.UnreadDue(ctx, model.AllMail(), noticeQuery(now))
	if err != nil || noticeSubjects(due) != "one" {
		t.Errorf("the notice finds the unread mail that was there before: %q %v", noticeSubjects(due), err)
	}
	if err := d.Migrate(ctx); err != nil { // a second run changes nothing
		t.Fatal(err)
	}
}

func TestDueByIDReturnsTheNamedMailThatIsStillUnreadAndUndecided(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	if err := d.Upsert(ctx, []model.Message{
		noticeMsg("A", noticeInbox, testStore, now.Add(-15*time.Minute), true),
		noticeMsg("B", noticeInbox, testStore, now.Add(-40*time.Minute), true),
		noticeMsg("C", noticeInbox, testStore, now.Add(-20*time.Minute), false),  // read in the index meanwhile
		noticeMsg("D", `box\Inbox\Sub`, "pst:x", now.Add(-3*24*time.Hour), true), // any folder, store and age: the client named it
		noticeMsg("E", noticeInbox, testStore, now.Add(-25*time.Minute), true),   // decided already
		noticeMsg("F", noticeInbox, testStore, now.Add(-26*time.Minute), true),   // not named
	}); err != nil {
		t.Fatal(err)
	}
	ids := noticeIDs(t, d, "A", "B", "C", "D", "E", "F")
	if err := d.SaveNotices(ctx, noticeHook, model.NoticeSkipped, []int64{ids["E"]}); err != nil {
		t.Fatal(err)
	}
	got, err := d.DueByID(ctx, model.AllMail(), noticeHook, []int64{ids["A"], ids["B"], ids["C"], ids["D"], ids["E"], 987654}, 7)
	if err != nil {
		t.Fatal(err)
	}
	if noticeSubjects(got) != "D B A" {
		t.Fatalf("got %q", noticeSubjects(got))
	}
	if got[2].Excerpt != "Body of" || got[2].SenderEmail != "jane@example.com" || got[2].StoreKey != testStore || got[2].ReceivedAt.IsZero() {
		t.Errorf("A: %+v", got[2])
	}
	// the decision of another hook does not count
	if got, _ := d.DueByID(ctx, model.AllMail(), "another", []int64{ids["E"]}, 0); noticeSubjects(got) != "E" || got[0].Excerpt != "" {
		t.Errorf("another hook: %+v", got)
	}
	if got, err := d.DueByID(ctx, model.AllMail(), noticeHook, nil, 10); err != nil || got != nil {
		t.Errorf("no numbers: %v %v", got, err)
	}
	if got, err := d.DueByID(ctx, model.AllMail(), noticeHook, []int64{ids["A"]}, -5); err != nil || len(got) != 1 || got[0].Excerpt != "" {
		t.Errorf("no text: %+v %v", got, err)
	}
	for _, scope := range []model.Scope{{Addrs: []string{"jane@example.com"}}, {Whole: true}} {
		if _, err := d.DueByID(ctx, scope, noticeHook, []int64{ids["A"]}, 10); !errors.Is(err, store.ErrOwnerOnly) {
			t.Errorf("%+v: %v", scope, err)
		}
	}
}
