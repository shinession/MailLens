package pg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

// withPeople makes an invented message that is about the given people.
func withPeople(entry, folder, subject, body, sender string, rs ...model.Recipient) model.Message {
	m := msg(entry, folder, subject, body, day(11, 20))
	m.SenderName, m.SenderEmail = "Sender of "+entry, sender
	m.Recipients, m.RecipientsRead = rs, true
	return m
}

func rcpt(kind int, name, addr string) model.Recipient {
	return model.Recipient{Kind: kind, Name: name, Address: addr}
}

// seedPeople stores four invented messages and returns their ids by entry id:
//
//	A  jane  -> una, cc ben, bcc cleo   box\Inbox          with an attachment
//	B  ben   -> una                     box\Inbox\Social
//	C  owner -> cleo                    box\Sent
//	D  dave  (recipients not read)      box\Inbox
func seedPeople(t *testing.T, d *DB) map[string]int64 {
	t.Helper()
	a := withPeople("A", `box\Inbox`, "Invoice for November", "The invoice is attached, please pay it.", "jane@example.com",
		rcpt(model.RcptTo, "Una", "una@example.com"), rcpt(model.RcptCc, "Ben", "ben@example.com"), rcpt(model.RcptBcc, "Cleo", "cleo@example.com"))
	a.BccNames = "Cleo"
	a.HasAttachments, a.AttachmentNames = true, "invoice.pdf"
	b := withPeople("B", `box\Inbox\Social`, "Lunch", "Shall we talk about the invoice at lunch?", "ben@example.com",
		rcpt(model.RcptTo, "Una", "una@example.com"))
	c := withPeople("C", `box\Sent`, "Our invoice", "Here is the invoice we promised.", "owner@example.com",
		rcpt(model.RcptTo, "Cleo", "cleo@example.com"))
	e := withPeople("D", `box\Inbox`, "Unread invoice", "The invoice of Dave.", "dave@example.com")
	e.RecipientsRead = false
	if err := d.Upsert(context.Background(), []model.Message{a, b, c, e}); err != nil {
		t.Fatal(err)
	}
	known, err := d.Known(context.Background(), testStore)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	for entry, k := range known {
		ids[entry] = k.ID
	}
	if err := d.SaveAttachments(context.Background(), ids["A"], []model.AttachmentRow{
		{Position: 1, FileName: "invoice.pdf", Size: 10, UID: "abc.pdf", MD5: "abc", Type: "pdf", State: model.AttSaved},
	}); err != nil {
		t.Fatal(err)
	}
	return ids
}

func subjects(hits []model.Hit) []string {
	out := ids(hits)
	slices.Sort(out)
	return out
}

func TestEveryKindOfSearchStaysInsideTheScope(t *testing.T) {
	d := openIT(t)
	seedPeople(t, d)
	ctx := context.Background()
	search := func(scope model.Scope, query, sortBy string) []string {
		t.Helper()
		r, err := d.Search(ctx, model.SearchParams{Query: query, Sort: sortBy, Limit: 50, Scope: scope})
		if err != nil {
			t.Fatalf("%+v %q %s: %v", scope, query, sortBy, err)
		}
		return subjects(r.Hits)
	}
	cases := []struct {
		who   string
		scope model.Scope
		want  []string
	}{
		{"the owner", model.AllMail(), []string{"Invoice for November", "Lunch", "Our invoice", "Unread invoice"}},
		{"a recipient (To)", model.MailOf("una@example.com"), []string{"Invoice for November", "Lunch"}},
		{"a recipient in Cc, and the sender of another", model.MailOf("ben@example.com"), []string{"Invoice for November", "Lunch"}},
		{"a recipient in Bcc, and the recipient of a sent mail", model.MailOf("cleo@example.com"), []string{"Invoice for November", "Our invoice"}},
		{"the sender", model.MailOf("jane@example.com"), []string{"Invoice for November"}},
		{"the sender of a mail whose recipients were not read", model.MailOf("dave@example.com"), []string{"Unread invoice"}},
		{"somebody else", model.MailOf("stranger@example.com"), nil},
		{"the address in capitals", model.MailOf("UNA@Example.COM"), []string{"Invoice for November", "Lunch"}},
		{"two addresses of one person", model.MailOf("una@example.com", "cleo@example.com"), []string{"Invoice for November", "Lunch", "Our invoice"}},
		{"nobody is asking", model.Scope{}, nil},
		{"a name is no address", model.Scope{Addrs: []string{"Sender of A", "Una", "jane"}}, nil},
	}
	for _, c := range cases {
		// the three shapes of the search: ranked, by date, and without a query (the newest first). Every invented message
		// holds the word, so the three find the same mail.
		for _, shape := range [][2]string{{"invoice", "relevance"}, {"invoice", "date"}, {"", ""}} {
			if got := search(c.scope, shape[0], shape[1]); !slices.Equal(got, c.want) {
				t.Errorf("%s (%q, %q): got %v, want %v", c.who, shape[0], shape[1], got, c.want)
			}
		}
	}
}

func TestAMessageOutsideTheScopeDoesNotExist(t *testing.T) {
	d := openIT(t)
	ids := seedPeople(t, d)
	ctx := context.Background()

	m, err := d.Message(ctx, ids["A"], model.MailOf("una@example.com"))
	if err != nil || m.Subject != "Invoice for November" {
		t.Fatalf("a recipient reads it: %v %v", m.Subject, err)
	}
	if !reflect.DeepEqual(m.BccAddrs, []string{"cleo@example.com"}) || m.BccNames != "Cleo" {
		t.Errorf("the store hands over the Bcc list, and the page decides who sees it: %v %q", m.BccAddrs, m.BccNames)
	}
	for who, scope := range map[string]model.Scope{
		"a stranger": model.MailOf("stranger@example.com"), "nobody": {}, "a name": {Addrs: []string{"Una"}},
	} {
		if _, err := d.Message(ctx, ids["A"], scope); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s: %v", who, err)
		}
	}
	if _, err := d.Message(ctx, ids["A"], model.AllMail()); err != nil {
		t.Errorf("the owner: %v", err)
	}
	// a number that is not taken and a number that is not theirs look the same
	_, errMissing := d.Message(ctx, 987654321, model.MailOf("una@example.com"))
	_, errOther := d.Message(ctx, ids["C"], model.MailOf("una@example.com"))
	if !errors.Is(errMissing, store.ErrNotFound) || !errors.Is(errOther, store.ErrNotFound) || errMissing.Error() != errOther.Error() {
		t.Errorf("%v / %v", errMissing, errOther)
	}
}

func TestAttachmentsFollowTheScopeOfTheirMessage(t *testing.T) {
	d := openIT(t)
	ids := seedPeople(t, d)
	ctx := context.Background()
	if refs, err := d.MessageAttachments(ctx, ids["A"], model.MailOf("cleo@example.com")); err != nil || len(refs) != 1 || refs[0].UID != "abc.pdf" {
		t.Errorf("a person who is in Bcc: %+v %v", refs, err)
	}
	if refs, err := d.MessageAttachments(ctx, ids["A"], model.AllMail()); err != nil || len(refs) != 1 {
		t.Errorf("the owner: %+v %v", refs, err)
	}
	for who, scope := range map[string]model.Scope{"a stranger": model.MailOf("stranger@example.com"), "nobody": {}} {
		if refs, err := d.MessageAttachments(ctx, ids["A"], scope); err != nil || len(refs) != 0 {
			t.Errorf("%s must not get the files of somebody else's mail: %+v %v", who, refs, err)
		}
	}
}

func TestFoldersAndCountsAreThoseOfTheScope(t *testing.T) {
	d := openIT(t)
	seedPeople(t, d)
	ctx := context.Background()
	folders := func(scope model.Scope) map[string]int64 {
		t.Helper()
		fs, err := d.Folders(ctx, scope)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int64{}
		for _, f := range fs {
			out[f.Path] = f.Count
		}
		return out
	}
	if got := folders(model.AllMail()); !reflect.DeepEqual(got, map[string]int64{`box\Inbox`: 2, `box\Inbox\Social`: 1, `box\Sent`: 1}) {
		t.Errorf("the owner: %v", got)
	}
	if got := folders(model.MailOf("una@example.com")); !reflect.DeepEqual(got, map[string]int64{`box\Inbox`: 1, `box\Inbox\Social`: 1}) {
		t.Errorf("a recipient must not learn the folders of mail that is not theirs: %v", got)
	}
	if got := folders(model.MailOf("cleo@example.com")); !reflect.DeepEqual(got, map[string]int64{`box\Inbox`: 1, `box\Sent`: 1}) {
		t.Errorf("%v", got)
	}
	if got := folders(model.Scope{}); len(got) != 0 {
		t.Errorf("nobody: %v", got)
	}
	for who, want := range map[string]int64{"owner": 4, "una": 2, "cleo": 2, "ben": 2, "dave": 1, "stranger": 0} {
		scope := model.AllMail()
		if who != "owner" {
			scope = model.MailOf(who + "@example.com")
		}
		if n, err := d.Count(ctx, scope); err != nil || n != want {
			t.Errorf("%s: %d %v, want %d", who, n, err, want)
		}
	}
	if n, err := d.Count(ctx, model.Scope{}); err != nil || n != 0 {
		t.Errorf("nobody: %d %v", n, err)
	}
}

func TestTheSearchStillRanksAndFiltersInsideTheScope(t *testing.T) {
	d := openIT(t)
	seedPeople(t, d)
	ctx := context.Background()
	scope := model.MailOf("una@example.com")
	r, err := d.Search(ctx, model.SearchParams{Query: "invoice", Folder: `box\Inbox`, Limit: 10, Scope: scope})
	if err != nil || len(r.Hits) != 2 || r.Hits[0].Subject != "Invoice for November" {
		t.Fatalf("the folder and everything below it, ranked: %+v %v", subjects(r.Hits), err)
	}
	r, err = d.Search(ctx, model.SearchParams{Query: "invoice", From: "ben", Limit: 10, Scope: scope})
	if err != nil || len(r.Hits) != 1 || r.Hits[0].Subject != "Lunch" {
		t.Errorf("From: %+v %v", subjects(r.Hits), err)
	}
	r, err = d.Search(ctx, model.SearchParams{Attachments: true, Limit: 10, Scope: scope})
	if err != nil || len(r.Hits) != 1 || r.Hits[0].Subject != "Invoice for November" {
		t.Errorf("attachments: %+v %v", subjects(r.Hits), err)
	}
	// the people one searches for are the names of the To and Cc lists, never the Bcc list
	r, err = d.Search(ctx, model.SearchParams{Query: "Cleo", Limit: 10, Scope: model.AllMail()})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range r.Hits {
		if h.Subject == "Invoice for November" {
			t.Errorf("the Bcc list must not be searchable: it was found by a name that only the Bcc list holds")
		}
	}
}

func TestTheCandidatesOfTheRankingAreLimitedToTheScope(t *testing.T) {
	d := openIT(t)
	d.maxCandidates = 100
	ctx := context.Background()
	var all []model.Message
	for i := 0; i < 150; i++ { // 150 newer messages of the owner that all hold the word, then the one of the person
		m := withPeople(fmt.Sprintf("N%03d", i), `box\Sent`, "Newer", "needle in a haystack", "owner@example.com", rcpt(model.RcptTo, "X", "x@example.com"))
		m.ReceivedAt = day(12, 1).Add(time.Duration(i) * time.Hour)
		all = append(all, m)
	}
	old := withPeople("OLD", `box\Inbox`, "Old but mine", "needle in a haystack", "jane@example.com", rcpt(model.RcptTo, "Una", "una@example.com"))
	old.ReceivedAt = day(1, 2)
	all = append(all, old)
	if err := d.Upsert(ctx, all); err != nil {
		t.Fatal(err)
	}
	r, err := d.Search(ctx, model.SearchParams{Query: "needle", Limit: 10, Scope: model.MailOf("una@example.com")})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Hits) != 1 || r.Hits[0].Subject != "Old but mine" || r.Truncated {
		t.Errorf("the ranking of a person must not be crowded out by mail that is not theirs: %v truncated=%v", subjects(r.Hits), r.Truncated)
	}
	r, err = d.Search(ctx, model.SearchParams{Query: "needle", Limit: 10, Scope: model.AllMail()})
	if err != nil || !r.Truncated {
		t.Errorf("the owner has more matches than candidates: truncated=%v %v", r.Truncated, err)
	}
}

func TestTheRecipientsPass(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	// messages indexed before the recipients were read: no recipients, not done
	plain := func(entry, sender string) model.Message {
		m := msg(entry, `box\Inbox`, "Old "+entry, "old text of "+entry, day(11, 2))
		m.SenderEmail = sender
		return m
	}
	broken := plain("E", "erin@example.com")
	broken.FetchError = "cannot be opened"
	if err := d.Upsert(ctx, []model.Message{plain("A", "Jane@Example.com"), plain("B", ""), plain("C", "cleo@example.com"), broken}); err != nil {
		t.Fatal(err)
	}
	pending, err := d.PendingRecipients(ctx, testStore)
	if err != nil || len(pending) != 3 {
		t.Fatalf("%+v %v (a message that could not be read is left out)", pending, err)
	}
	var idA int64
	for _, p := range pending {
		if p.EntryID == "A" {
			idA = p.ID
			if p.SenderEmail != "Jane@Example.com" {
				t.Errorf("the pass needs the sender to say who the message is about: %q", p.SenderEmail)
			}
		}
	}
	// the sender alone was enough to make the message theirs at once
	if n, _ := d.Count(ctx, model.MailOf("jane@example.com")); n != 1 {
		t.Errorf("a message belongs to its sender before the recipients are read: %d", n)
	}
	a := model.AddressesOf("Jane@Example.com", []model.Recipient{rcpt(model.RcptTo, "Una", "una@example.com"), rcpt(model.RcptBcc, "Cleo", "cleo@example.com")})
	if err := d.SaveRecipients(ctx, idA, model.RecipientsUpdate{People: a.People, BccAddrs: a.Bcc, BccNames: "Cleo"}); err != nil {
		t.Fatal(err)
	}
	if st, err := d.Status(ctx, model.AllMail()); err != nil || st.RecipientsPending != 2 { // B and C wait, E cannot be opened, A is done
		t.Errorf("the status counts what the pass still has to read, without the message that cannot be opened: %+v %v", st.RecipientsPending, err)
	}
	if n, _ := d.Count(ctx, model.MailOf("una@example.com")); n != 1 {
		t.Errorf("a recipient sees it once the recipients are saved: %d", n)
	}
	if n, _ := d.Count(ctx, model.MailOf("cleo@example.com")); n != 2 { // as a Bcc of A and as the sender of C
		t.Errorf("%d", n)
	}
	pending, _ = d.PendingRecipients(ctx, testStore)
	if len(pending) != 2 {
		t.Errorf("a message that is done is not pending: %+v", pending)
	}
	m, err := d.Message(ctx, idA, model.AllMail())
	if err != nil || !reflect.DeepEqual(m.BccAddrs, []string{"cleo@example.com"}) || m.BccNames != "Cleo" {
		t.Errorf("%+v %v", m.BccAddrs, err)
	}
	if err := d.SaveRecipients(ctx, 987654321, model.RecipientsUpdate{}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a message that is gone: %v", err)
	}
	// nil lists are fine for a column that is NOT NULL
	if err := d.SaveRecipients(ctx, idA, model.RecipientsUpdate{}); err != nil {
		t.Errorf("empty lists: %v", err)
	}
}

func TestReadingAMessageAgainKeepsWhatIsKnownOfItsRecipients(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	m := withPeople("A", `box\Inbox`, "Report", "the report text", "jane@example.com", rcpt(model.RcptTo, "Una", "una@example.com"))
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Count(ctx, model.MailOf("una@example.com")); n != 1 {
		t.Fatalf("%d", n)
	}
	// the item cannot be opened this time: no recipients were read, and the row keeps the ones it has
	again := m
	again.Recipients, again.RecipientsRead, again.FetchError, again.Body = nil, false, "cannot be opened", ""
	if err := d.Upsert(ctx, []model.Message{again}); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Count(ctx, model.MailOf("una@example.com")); n != 1 {
		t.Errorf("a read that failed must not wipe the recipients: %d", n)
	}
	// a read that worked replaces them: Una was taken off the list
	changed := withPeople("A", `box\Inbox`, "Report", "the report text", "jane@example.com", rcpt(model.RcptTo, "Ben", "ben@example.com"))
	if err := d.Upsert(ctx, []model.Message{changed}); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Count(ctx, model.MailOf("una@example.com")); n != 0 {
		t.Errorf("the recipients of the last good read are the truth: %d", n)
	}
	if n, _ := d.Count(ctx, model.MailOf("ben@example.com")); n != 1 {
		t.Errorf("%d", n)
	}
	// a message that could not be read the first time belongs to its sender and waits for the pass
	first := withPeople("B", `box\Inbox`, "Broken", "", "dave@example.com")
	first.RecipientsRead, first.FetchError = false, "cannot be opened"
	if err := d.Upsert(ctx, []model.Message{first}); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Count(ctx, model.MailOf("dave@example.com")); n != 1 {
		t.Errorf("%d", n)
	}
}

// A read that could not get the recipients (the text came, they did not) never takes anything from a person: what is
// known stays, the sender that the message has now joins, and the row waits for the recipients pass again, which replaces
// the list with the truth.
func TestARereadWithoutRecipientsKeepsTheKnownOnesAndWaitsForThePass(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	m := withPeople("A", `box\Inbox`, "Report", "the report text", "jane@example.com",
		rcpt(model.RcptTo, "Una", "una@example.com"), rcpt(model.RcptBcc, "Cleo", "cleo@example.com"))
	m.BccNames = "Cleo"
	if err := d.Upsert(ctx, []model.Message{m}); err != nil {
		t.Fatal(err)
	}
	if p, err := d.PendingRecipients(ctx, testStore); err != nil || len(p) != 0 {
		t.Fatalf("a message whose recipients were read is not pending: %+v %v", p, err)
	}
	known, _ := d.Known(ctx, testStore)
	id := known["A"].ID

	// the item was edited and read again: its text came, its recipients could not be read (and there is no fetch error)
	again := m
	again.Body, again.SenderEmail = "the report text, edited", "jim@example.com"
	again.Recipients, again.RecipientsRead, again.BccNames = nil, false, ""
	if err := d.Upsert(ctx, []model.Message{again}); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]int64{
		"una@example.com":  1, // known recipients stay
		"cleo@example.com": 1,
		"jim@example.com":  1, // the sender the message has now sees it at once
		"jane@example.com": 1, // and the old one is not taken away by a read that failed: the pass does that
	} {
		if n, _ := d.Count(ctx, model.MailOf(who)); n != want {
			t.Errorf("%s sees %d, want %d", who, n, want)
		}
	}
	if got, err := d.Message(ctx, id, model.AllMail()); err != nil || !reflect.DeepEqual(got.BccAddrs, []string{"cleo@example.com"}) || got.BccNames != "Cleo" {
		t.Errorf("the Bcc list is kept as well: %+v %q %v", got.BccAddrs, got.BccNames, err)
	}
	p, err := d.PendingRecipients(ctx, testStore)
	if err != nil || len(p) != 1 || p[0].ID != id || p[0].SenderEmail != "jim@example.com" {
		t.Fatalf("the recipients of a changed message are read again: %+v %v", p, err)
	}
	if st, err := d.Status(ctx, model.AllMail()); err != nil || st.RecipientsPending != 1 {
		t.Errorf("the status counts it: %d %v", st.RecipientsPending, err)
	}

	// the pass reads them: the list is now the truth, whoever is not on it loses the message
	a := model.AddressesOf("jim@example.com", []model.Recipient{rcpt(model.RcptTo, "Una", "una@example.com")})
	if err := d.SaveRecipients(ctx, id, model.RecipientsUpdate{People: a.People, BccAddrs: a.Bcc}); err != nil {
		t.Fatal(err)
	}
	for who, want := range map[string]int64{"una@example.com": 1, "jim@example.com": 1, "jane@example.com": 0, "cleo@example.com": 0} {
		if n, _ := d.Count(ctx, model.MailOf(who)); n != want {
			t.Errorf("after the pass %s sees %d, want %d", who, n, want)
		}
	}
	if p, _ := d.PendingRecipients(ctx, testStore); len(p) != 0 {
		t.Errorf("%+v", p)
	}

	// an item that cannot be opened at all keeps its people too, and is not pending: there is nothing to open
	broken := again
	broken.FetchError, broken.Body = "cannot be opened", ""
	if err := d.Upsert(ctx, []model.Message{broken}); err != nil {
		t.Fatal(err)
	}
	if n, _ := d.Count(ctx, model.MailOf("una@example.com")); n != 1 {
		t.Errorf("%d", n)
	}
	if p, _ := d.PendingRecipients(ctx, testStore); len(p) != 0 {
		t.Errorf("a message that cannot be opened is not pending: %+v", p)
	}
}

// The state of the whole index is for the owner of the mailbox, and the store says so itself.
func TestTheStateOfTheIndexIsForTheOwnerOnly(t *testing.T) {
	d := openIT(t)
	seedPeople(t, d)
	ctx := context.Background()
	if st, err := d.Status(ctx, model.AllMail()); err != nil || st.Messages != 4 {
		t.Fatalf("the owner: %+v %v", st, err)
	}
	for who, sc := range map[string]model.Scope{
		"a person": model.MailOf("una@example.com"), "nobody": {}, "a scope made by hand": {Addrs: []string{"una@example.com"}},
	} {
		if st, err := d.Status(ctx, sc); !errors.Is(err, store.ErrOwnerOnly) || st.Messages != 0 || st.DBSizeBytes != 0 {
			t.Errorf("%s must not learn anything about the index: %+v %v", who, st, err)
		}
	}
}

// A folder or a sender filter narrows what a person sees, never widens it: every shape of the search keeps the scope in
// front of the filters that have an OR inside.
func TestTheFilterOfAFolderOrASenderNeverWidensTheScope(t *testing.T) {
	d := openIT(t)
	seedPeople(t, d)
	ctx := context.Background()
	// a message of somebody else in a subfolder of the folder that is searched
	private := withPeople("F", `box\Inbox\Private`, "Private invoice", "An invoice that nobody but Cleo may read.", "owner@example.com",
		rcpt(model.RcptTo, "Cleo", "cleo@example.com"))
	if err := d.Upsert(ctx, []model.Message{private}); err != nil {
		t.Fatal(err)
	}
	una := model.MailOf("una@example.com")
	mine := map[string]bool{"Invoice for November": true, "Lunch": true}
	for _, shape := range [][2]string{{"invoice", "relevance"}, {"invoice", "date"}, {"", ""}} {
		for name, p := range map[string]model.SearchParams{
			"the folder, with everything below it":      {Folder: `box\Inbox`},
			"the private subfolder itself":              {Folder: `box\Inbox\Private`},
			"the name of a sender of somebody else":     {From: "Sender of F"},
			"the name of another sender":                {From: "Sender of C"},
			"the address of the sender of other mail":   {From: "owner@example.com"},
			"a sender and a folder":                     {From: "owner@example.com", Folder: `box\Inbox`},
			"a part of the name of every sender":        {From: "Sender of"},
			"a part of the address of every sender":     {From: "@example.com"},
			"a part of the folder that is not theirs":   {Folder: `box\Inbox\Pri`},
			"the folder of mail that is not theirs":     {Folder: `box\Sent`},
			"a folder, a sender and the attachment box": {Folder: `box\Inbox`, From: "Sender", Attachments: true},
		} {
			p.Query, p.Sort, p.Limit, p.Scope = shape[0], shape[1], 50, una
			r, err := d.Search(ctx, p)
			if err != nil {
				t.Fatalf("%s %v: %v", name, shape, err)
			}
			for _, h := range r.Hits {
				if !mine[h.Subject] {
					t.Errorf("%s %v: %q is not Una's and was found", name, shape, h.Subject)
				}
			}
		}
		// the filters still work inside the scope (the other half of the check: a filter that finds nothing proves nothing)
		pos := map[string]model.SearchParams{
			"the folder, with everything below it": {Folder: `box\Inbox`},
			"a sender of hers":                     {From: "Sender of A"},
			"the address of a sender of hers":      {From: "ben@example.com"},
		}
		want := map[string]int{"the folder, with everything below it": 2, "a sender of hers": 1, "the address of a sender of hers": 1}
		for name, p := range pos {
			p.Query, p.Sort, p.Limit, p.Scope = shape[0], shape[1], 50, una
			r, err := d.Search(ctx, p)
			if err != nil || len(r.Hits) != want[name] {
				t.Errorf("%s %v: %d hits (want %d) %v", name, shape, len(r.Hits), want[name], err)
			}
		}
	}
}

// Version 2 databases exist: the sender of every message is theirs at once, and the recipients wait for the pass.
func TestMigrationOfAnOlderDatabaseMakesTheSenderThePersonOfTheMessage(t *testing.T) {
	d := openITAt(t, 2)
	ctx := context.Background()
	for _, stmt := range []string{
		`INSERT INTO {s}.message (store_key, entry_id, folder_path, subject, sender_email, received_at) VALUES
			('mailbox:test', 'A', 'box', 'one',   'Jane.Doe@Example.com', now()),
			('mailbox:test', 'B', 'box', 'two',   '',                    now()),
			('mailbox:test', 'C', 'box', 'three', 'not an address',      now()),
			('mailbox:test', 'D', 'box', 'four',  '  spaced@example.com ', now()),
			('mailbox:test', 'E', 'box', 'five',  E'\tTab@Example.com\r\n', now()),
			('mailbox:test', 'F', 'box', 'six',   'a@@b',                now()),
			('mailbox:test', 'G', 'box', 'seven', 'x@y.example,z@w.example', now()),
			('mailbox:test', 'H', 'box', 'eight', '@example.com',        now())`,
	} {
		if _, err := d.pool.Exec(ctx, d.q(stmt)); err != nil {
			t.Fatal(err)
		}
	}
	if v, _ := d.SchemaVersion(ctx); v != 2 {
		t.Fatalf("the test database must be at version 2, it is at %d", v)
	}
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if v, _ := d.SchemaVersion(ctx); v != LatestSchemaVersion() || v < 3 {
		t.Fatalf("version %d", v)
	}
	if n, _ := d.Count(ctx, model.MailOf("jane.doe@example.com")); n != 1 {
		t.Errorf("the sender is the person of the message: %d", n)
	}
	var a, b, c int
	row := d.pool.QueryRow(ctx, d.q(`SELECT
		(SELECT count(*) FROM {s}.message WHERE people <> '{}'),
		(SELECT count(*) FROM {s}.message WHERE recipients_done_at IS NULL),
		(SELECT count(*) FROM {s}.message WHERE bcc_names = '' AND bcc_addrs = '{}')`))
	if err := row.Scan(&a, &b, &c); err != nil {
		t.Fatal(err)
	}
	if a != 3 || b != 8 || c != 8 {
		t.Errorf("people set for %d (want 3: the three that are an address), recipients pending for %d (want 8), empty Bcc for %d (want 8)", a, b, c)
	}
	for _, addr := range []string{"jane.doe@example.com", "spaced@example.com", "tab@example.com"} {
		if n, _ := d.Count(ctx, model.MailOf(addr)); n != 1 {
			t.Errorf("%s: the sender is trimmed and lower case: %d", addr, n)
		}
	}
	pending, err := d.PendingRecipients(ctx, "mailbox:test")
	if err != nil || len(pending) != 8 {
		t.Errorf("every old message waits for the pass: %+v %v", pending, err)
	}
	// a second run changes nothing
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
}

// openITAt is openIT with a database that is only migrated up to the given version, as an older release left it.
func openITAt(t *testing.T, version int) *DB {
	t.Helper()
	dsn := os.Getenv("MAILLENS_TEST_PG")
	if dsn == "" {
		t.Skip("MAILLENS_TEST_PG is not set: the PostgreSQL tests are skipped")
	}
	ctx := context.Background()
	d, err := OpenDSN(ctx, dsn, itSchema, 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() { _, _ = d.pool.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+itSchema+` CASCADE`) }
	drop()
	t.Cleanup(func() { drop(); d.Close() })
	for _, stmt := range []string{`CREATE SCHEMA {s}`, `CREATE TABLE {s}.schema_version (version integer NOT NULL)`} {
		if _, err := d.pool.Exec(ctx, d.q(stmt)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < version; i++ {
		for _, stmt := range migrations[i] {
			if _, err := d.pool.Exec(ctx, d.q(stmt)); err != nil {
				t.Fatalf("migration %d: %v", i+1, err)
			}
		}
		if _, err := d.pool.Exec(ctx, d.q(`INSERT INTO {s}.schema_version (version) VALUES ($1)`), i+1); err != nil {
			t.Fatal(err)
		}
	}
	return d
}
