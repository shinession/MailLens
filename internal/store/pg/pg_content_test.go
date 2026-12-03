package pg

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

// storeOne stores an invented message and returns its id.
func storeOne(t *testing.T, d *DB, m model.Message) int64 {
	t.Helper()
	ctx := context.Background()
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	known, err := d.Known(ctx, m.StoreKey)
	if err != nil {
		t.Fatal(err)
	}
	return known[m.EntryID].ID
}

func countWhere(t *testing.T, d *DB, where string) int {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(context.Background(), d.q(`SELECT count(*) FROM {s}.message WHERE `+where)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// Databases of version 3 exist: their messages have no layout yet, nobody is unread, and the folders are scanned
// completely once so that the mail that is unread now is found.
func TestMigrationFourPreparesTheContentPassAndTheUnreadScan(t *testing.T) {
	d := openITAt(t, 3)
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO {s}.message (store_key, entry_id, folder_path, subject, sender_email, received_at) VALUES
			('mailbox:test', 'A', 'box', 'one', 'jane@example.com', now()),
			('mailbox:test', 'B', 'box', 'two', 'jane@example.com', now())`,
		`INSERT INTO {s}.scan_state (store_key, folder_path, watermark, item_count, indexed_count, last_full_at)
			VALUES ('mailbox:test', 'box', now(), 2, 2, now())`,
	} {
		if _, err := d.pool.Exec(ctx, d.q(stmt)); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.SchemaVersion(ctx); v != LatestSchemaVersion() || v < 4 {
		t.Fatalf("version %d", v)
	}
	if n := countWhere(t, d, `unread = false AND body_html = '' AND recipients = '[]'::jsonb AND content_done_at IS NULL`); n != 2 {
		t.Errorf("every old message waits for the content pass and is read: %d", n)
	}
	pending, err := d.PendingContent(ctx, "mailbox:test", false)
	if err != nil || len(pending) != 2 {
		t.Errorf("%v %v", pending, err)
	}
	if st, err := d.Status(ctx, model.AllMail()); err != nil || st.ContentPending != 2 {
		t.Errorf("%+v %v", st, err)
	}
	states, err := d.ScanStates(ctx, "mailbox:test")
	if err != nil || len(states) != 1 || !states["box"].Watermark.IsZero() || !states["box"].LastFullAt.IsZero() {
		t.Errorf("the next run scans every folder completely: %+v %v", states, err)
	}
	if err := d.Migrate(ctx); err != nil { // a second run changes nothing
		t.Fatal(err)
	}
}

func TestTheReadStateIsStoredWithTheMessageAndFiltersTheSearch(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	a := msg("A", `box\Inbox`, "Invoice one", "The invoice is here.", day(11, 20))
	a.Unread = true
	b := msg("B", `box\Inbox`, "Invoice two", "The invoice is read.", day(11, 21))
	c := msg("C", `box\Inbox`, "Invoice three", "The invoice is unread too.", day(11, 22))
	c.Unread = true
	if err := d.Upsert(ctx, []model.Message{a, b, c}); err != nil {
		t.Fatal(err)
	}
	search := func(p model.SearchParams) []string {
		t.Helper()
		p.Limit, p.Scope = 50, model.AllMail()
		r, err := d.Search(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		return ids(r.Hits)
	}
	// newest first, and the flag comes out with each hit
	r, err := d.Search(ctx, model.SearchParams{Limit: 50, Scope: model.AllMail()})
	if err != nil || len(r.Hits) != 3 || !r.Hits[0].Unread || r.Hits[1].Unread || !r.Hits[2].Unread {
		t.Fatalf("%+v %v", r.Hits, err)
	}
	for _, shape := range []model.SearchParams{{}, {Query: "invoice"}, {Query: "invoice", Sort: "date"}, {Query: "invoice", Sort: "relevance"}} {
		all := search(shape)
		shape.Unread = true
		un := search(shape)
		if len(all) != 3 || len(un) != 2 {
			t.Errorf("%+v: %v %v", shape, all, un)
		}
		for _, s := range un {
			if s == "Invoice two" {
				t.Errorf("%+v: a read mail is not unread: %v", shape, un)
			}
		}
	}
	if n, _ := d.Count(ctx, model.AllMail()); n != 3 {
		t.Errorf("%d", n)
	}

	// UpdateMeta changes the state without the text
	known, _ := d.Known(ctx, testStore)
	if !known["A"].Unread || known["B"].Unread {
		t.Fatalf("Known reports the state: %+v", known)
	}
	if err := d.UpdateMeta(ctx, []model.MetaUpdate{{ID: known["A"].ID, FolderPath: `box\Inbox`, ModifiedAt: day(11, 25), Importance: 1, Unread: false}}); err != nil {
		t.Fatal(err)
	}
	if got := search(model.SearchParams{Unread: true}); len(got) != 1 || got[0] != "Invoice three" {
		t.Errorf("after reading A: %v", got)
	}
	m, err := d.Message(ctx, known["C"].ID, model.AllMail())
	if err != nil || !m.Unread {
		t.Errorf("the message carries it: %+v %v", m.Unread, err)
	}
}

func TestUnreadStaysInsideTheScope(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	a := withPeople("A", `box\Inbox`, "Invoice for una", "invoice a", "jane@example.com", rcpt(model.RcptTo, "Una", "una@example.com"))
	a.Unread = true
	b := withPeople("B", `box\Inbox`, "Invoice for ben", "invoice b", "jane@example.com", rcpt(model.RcptTo, "Ben", "ben@example.com"))
	b.Unread = true
	if err := d.Upsert(ctx, []model.Message{a, b}); err != nil {
		t.Fatal(err)
	}
	r, err := d.Search(ctx, model.SearchParams{Unread: true, Limit: 50, Scope: model.MailOf("una@example.com")})
	if err != nil || len(r.Hits) != 1 || r.Hits[0].Subject != "Invoice for una" {
		t.Errorf("the filter never widens the scope: %+v %v", r.Hits, err)
	}
	if r, err := d.Search(ctx, model.SearchParams{Unread: true, Limit: 50, Scope: model.MailOf()}); err != nil || len(r.Hits) != 0 {
		t.Errorf("%+v %v", r.Hits, err)
	}
}

func TestReadingAMailAgainKeepsItsLayoutUnlessTheTextChanged(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	m := msg("A", `box\Inbox`, "Layout", "the text of the mail", day(11, 20))
	id := storeOne(t, d, m)
	if err := d.SaveContent(ctx, id, model.ContentUpdate{HTML: "<p>the text of the mail</p>"}); err != nil {
		t.Fatal(err)
	}
	if n := countWhere(t, d, `content_done_at IS NOT NULL`); n != 1 {
		t.Fatalf("done: %d", n)
	}

	// the mail was read in Outlook: another size, the same text
	m.SizeBytes += 372
	m.Unread = false
	m.ModifiedAt = day(11, 22)
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if n := countWhere(t, d, `content_done_at IS NOT NULL AND body_html = '<p>the text of the mail</p>'`); n != 1 {
		t.Errorf("the layout is kept when only the size moved: %d", n)
	}

	// the text changed: the layout is read again; the old one stays until the pass has written the new one, which is
	// better than showing nothing
	m.Body = "another text"
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if n := countWhere(t, d, `content_done_at IS NULL`); n != 1 {
		t.Errorf("a changed text is read again: %d", n)
	}
	pending, _ := d.PendingContent(ctx, testStore, false)
	if len(pending) != 1 || pending[0].ID != id {
		t.Errorf("%+v", pending)
	}
}

func TestTheContentOfAMessageIsStoredAndFoundByItsPictures(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	a := withPeople("A", `box\Inbox`, "With a picture", "text a", "jane@example.com", rcpt(model.RcptTo, "Una", "una@example.com"))
	b := withPeople("B", `box\Inbox`, "For somebody else", "text b", "jane@example.com", rcpt(model.RcptTo, "Ben", "ben@example.com"))
	if err := d.Upsert(ctx, []model.Message{a, b}); err != nil {
		t.Fatal(err)
	}
	known, _ := d.Known(ctx, testStore)
	ida, idb := known["A"].ID, known["B"].ID

	rcpts := []model.Recipient{rcpt(model.RcptTo, "Una Ng", "una@example.com"), rcpt(model.RcptCc, "Ben", "ben@example.com"), rcpt(model.RcptBcc, "Cleo", "cleo@example.com")}
	err := d.SaveContent(ctx, ida, model.ContentUpdate{
		HTML: `<p>text a <img src="cid:logo@x"> <img src="cid:lost@x"></p>`, Recipients: rcpts, RecipientsRead: true,
		Inline: []model.InlineRow{
			{ContentID: "logo@x", Position: 1, FileName: "logo.png", Size: 11, UID: "aaa.png", MD5: "aaa", Type: "png", State: model.AttSaved},
			{ContentID: "lost@x", Position: 2, FileName: "lost.png", Size: 22, State: model.AttError},
			{ContentID: "logo2@x", Position: 1, FileName: "logo.png", Size: 11, UID: "aaa.png", MD5: "aaa", Type: "png", State: model.AttSaved}, // the same file under a second reference
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SaveContent(ctx, idb, model.ContentUpdate{HTML: "<p>text b</p>"}); err != nil {
		t.Fatal(err)
	}

	got, err := d.MessageHTML(ctx, ida, model.AllMail())
	if err != nil || !strings.Contains(got.HTML, "cid:logo@x") || len(got.Inline) != 2 || got.Inline[0].ContentID != "logo2@x" || got.Inline[0].UID != "aaa.png" ||
		got.Inline[1].ContentID != "logo@x" || got.Inline[1].Size != 11 {
		t.Fatalf("only the pictures that were saved are offered, by their reference: %+v %v", got, err)
	}

	// the message shows who it went to, with names and addresses
	m, err := d.Message(ctx, ida, model.AllMail())
	if err != nil || !m.HasHTML || len(m.RecipientList) != 3 || m.RecipientList[0].Name != "Una Ng" || m.RecipientList[1].Kind != model.RcptCc || m.RecipientList[2].Address != "cleo@example.com" {
		t.Errorf("%+v %v", m.RecipientList, err)
	}
	if m2, _ := d.Message(ctx, idb, model.AllMail()); !m2.HasHTML || len(m2.RecipientList) != 1 || m2.RecipientList[0].Name != "Ben" {
		t.Errorf("the recipients that were read with the mail are shown until the content pass reads them again: %+v", m2.RecipientList)
	}

	// writing again replaces the pictures; a failed read of the recipients keeps what is there
	err = d.SaveContent(ctx, ida, model.ContentUpdate{HTML: `<p>new</p>`, RecipientsRead: false, Inline: []model.InlineRow{
		{ContentID: "other@x", Position: 3, FileName: "o.gif", Size: 5, UID: "bbb.gif", MD5: "bbb", Type: "gif", State: model.AttSaved},
	}})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = d.MessageHTML(ctx, ida, model.AllMail())
	if got.HTML != "<p>new</p>" || len(got.Inline) != 1 || got.Inline[0].ContentID != "other@x" {
		t.Errorf("%+v", got)
	}
	if m, _ := d.Message(ctx, ida, model.AllMail()); len(m.RecipientList) != 3 {
		t.Errorf("the known recipients stay when Outlook gave none: %+v", m.RecipientList)
	}

	if err := d.SaveContent(ctx, 987654, model.ContentUpdate{HTML: "x"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a message that is gone: %v", err)
	}
}

func TestTheHTMLOfAMessageIsOnlyGivenInsideTheScope(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	a := withPeople("A", `box\Inbox`, "For una", "text a", "jane@example.com", rcpt(model.RcptTo, "Una", "una@example.com"))
	b := withPeople("B", `box\Inbox`, "For ben", "text b", "jane@example.com", rcpt(model.RcptTo, "Ben", "ben@example.com"))
	if err := d.Upsert(ctx, []model.Message{a, b}); err != nil {
		t.Fatal(err)
	}
	known, _ := d.Known(ctx, testStore)
	for _, e := range []string{"A", "B"} {
		err := d.SaveContent(ctx, known[e].ID, model.ContentUpdate{HTML: "<p>" + e + "</p>", Inline: []model.InlineRow{
			{ContentID: "p@x", Position: 1, FileName: "p.png", Size: 3, UID: e + ".png", MD5: e, Type: "png", State: model.AttSaved},
		}})
		if err != nil {
			t.Fatal(err)
		}
	}
	una, ben := model.MailOf("una@example.com"), model.MailOf("ben@example.com")
	cases := []struct {
		name  string
		scope model.Scope
		id    string
		ok    bool
	}{
		{"the administrator, A", model.AllMail(), "A", true},
		{"the administrator, B", model.AllMail(), "B", true},
		{"una, her own", una, "A", true},
		{"una, the one of ben", una, "B", false},
		{"ben, the one of una", ben, "A", false},
		{"nobody", model.MailOf(), "A", false},
		{"a person without an address", model.MailOf(""), "A", false},
	}
	for _, c := range cases {
		got, err := d.MessageHTML(ctx, known[c.id].ID, c.scope)
		switch {
		case c.ok && (err != nil || got.HTML != "<p>"+c.id+"</p>" || len(got.Inline) != 1):
			t.Errorf("%s: %+v %v", c.name, got, err)
		case !c.ok && !errors.Is(err, store.ErrNotFound):
			t.Errorf("%s: outside the scope it is not found: %+v %v", c.name, got, err)
		case !c.ok && (got.HTML != "" || len(got.Inline) != 0):
			t.Errorf("%s: nothing leaks with the error: %+v", c.name, got)
		}
	}
	if _, err := d.MessageHTML(ctx, 987654, model.AllMail()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a message that does not exist: %v", err)
	}
}

func TestMessagesThatCouldNotBeReadAreNotPendingAndARetryPutsFailedPicturesBack(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	ok := msg("A", `box\Inbox`, "Fine", "fine", day(11, 20))
	bad := msg("B", `box\Inbox`, "Broken", "", day(11, 21))
	bad.FetchError = "cannot be opened"
	if err := d.Upsert(ctx, []model.Message{ok, bad}); err != nil {
		t.Fatal(err)
	}
	pending, err := d.PendingContent(ctx, testStore, false)
	if err != nil || len(pending) != 1 {
		t.Fatalf("a message without a text has no layout to read: %+v %v", pending, err)
	}
	if err := d.SaveContent(ctx, pending[0].ID, model.ContentUpdate{HTML: "<p>x</p>", Inline: []model.InlineRow{
		{ContentID: "p@x", Position: 1, FileName: "p.png", Size: 3, State: model.AttError},
	}}); err != nil {
		t.Fatal(err)
	}
	if p, _ := d.PendingContent(ctx, testStore, false); len(p) != 0 {
		t.Errorf("done: %+v", p)
	}
	if p, _ := d.PendingContent(ctx, testStore, true); len(p) != 1 || p[0].ID != pending[0].ID {
		t.Errorf("with the retry the message whose picture failed is pending again: %+v", p)
	}
	if st, _ := d.Status(ctx, model.AllMail()); st.ContentPending != 1 {
		t.Errorf("%+v", st)
	}
}

func TestTheFilesOfPicturesAreKeptWhileAMessageShowsThem(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	id := storeOne(t, d, msg("A", `box\Inbox`, "Picture", "text", day(11, 20)))
	if err := d.SaveContent(ctx, id, model.ContentUpdate{HTML: "<p>x</p>", Inline: []model.InlineRow{
		{ContentID: "p@x", Position: 1, FileName: "p.png", Size: 3, UID: "ccc.png", MD5: "ccc", Type: "png", State: model.AttSaved},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, d.q(`UPDATE {s}.attachment SET added_at = now() - interval '2 days'`)); err != nil {
		t.Fatal(err)
	}
	orphans, err := d.Orphans(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(orphans) != 0 {
		t.Fatalf("a file that a layout shows is not an orphan: %+v %v", orphans, err)
	}
	if gone, err := d.ForgetAttachment(ctx, "ccc.png"); err != nil || gone {
		t.Errorf("and it is not forgotten: %v %v", gone, err)
	}

	// when the message is deleted its references go with it, and the file is an orphan then
	if err := d.Delete(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	orphans, err = d.Orphans(ctx, time.Now().Add(-time.Hour))
	if err != nil || len(orphans) != 1 || orphans[0].UID != "ccc.png" {
		t.Errorf("%+v %v", orphans, err)
	}
	if gone, err := d.ForgetAttachment(ctx, "ccc.png"); err != nil || !gone {
		t.Errorf("%v %v", gone, err)
	}
}

func TestTheRecipientsToShowComeFromTheLastGoodRead(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	m := withPeople("A", `box\Inbox`, "Who", "text", "jane@example.com", rcpt(model.RcptTo, "Una Ng", "una@example.com"), rcpt(model.RcptBcc, "Cleo", "cleo@example.com"))
	id := storeOne(t, d, m)
	got, err := d.Message(ctx, id, model.AllMail())
	if err != nil || len(got.RecipientList) != 2 || got.RecipientList[0].Name != "Una Ng" || got.RecipientList[1].Kind != model.RcptBcc {
		t.Fatalf("%+v %v", got.RecipientList, err)
	}
	// a re-read whose recipients could not be read leaves the list as it was
	m.RecipientsRead, m.Recipients = false, nil
	m.SizeBytes++
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	got, _ = d.Message(ctx, id, model.AllMail())
	if len(got.RecipientList) != 2 {
		t.Errorf("a failed read does not shrink what is shown: %+v", got.RecipientList)
	}
	// and a good read replaces it
	m.RecipientsRead, m.Recipients = true, []model.Recipient{rcpt(model.RcptTo, "Only", "only@example.com")}
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	got, _ = d.Message(ctx, id, model.AllMail())
	if len(got.RecipientList) != 1 || got.RecipientList[0].Name != "Only" {
		t.Errorf("%+v", got.RecipientList)
	}
}
