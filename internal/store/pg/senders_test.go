package pg

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"maillens/internal/model"
)

// These tests need the scratch PostgreSQL of pg_integration_test.go (MAILLENS_TEST_PG).

const jane = "jane.doe@example.com"

// mailFrom is a mail of a sender with a name and an address (the address may be empty: what Outlook gives for the mail that
// the account sent itself).
func mailFrom(store, entry, name, address string) model.Message {
	m := mailIn(store, entry, "<"+entry+"@example.com>", "Subject of "+entry, day(11, 20))
	m.SenderName, m.SenderEmail = name, address
	return m
}

func senderOf(t *testing.T, d *DB, store, entry string) string {
	t.Helper()
	m, err := d.Message(context.Background(), idOf(t, d, store, entry), model.AllMail())
	if err != nil {
		t.Fatal(err)
	}
	return m.SenderEmail
}

func peopleOf(t *testing.T, d *DB, store, entry string) []string {
	t.Helper()
	var p []string
	if err := d.pool.QueryRow(context.Background(), d.q(`SELECT people FROM {s}.message WHERE id = $1`), idOf(t, d, store, entry)).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

func visibleTo(t *testing.T, d *DB, address string) int {
	t.Helper()
	res, err := d.Search(context.Background(), model.SearchParams{Scope: model.MailOf(address), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return len(res.Hits)
}

func fix(t *testing.T, d *DB, owner string, apply, all bool) model.SenderReport {
	t.Helper()
	rep, err := d.FixSenders(context.Background(), owner, apply, all)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestKnownSaysWhetherAMessageHasASenderAddress(t *testing.T) {
	d := openIT(t)
	put(t, d, mailFrom(boxStore, "A", "Jane Doe", ""), mailFrom(boxStore, "B", "Bob Roe", "bob@example.com"))
	k, err := d.Known(context.Background(), boxStore)
	if err != nil {
		t.Fatal(err)
	}
	if k["A"].SenderEmail != "" || k["B"].SenderEmail != "bob@example.com" {
		t.Errorf("known: %+v %+v", k["A"], k["B"])
	}
}

func TestUpdateSendersGivesAMessageItsSenderAndItsSenderMayFindIt(t *testing.T) {
	d := openIT(t)
	put(t, d, mailFrom(boxStore, "A", "Jane Doe", ""))
	if n := visibleTo(t, d, jane); n != 0 {
		t.Fatalf("without an address the message is not about the sender: %d", n)
	}
	if got := peopleOf(t, d, boxStore, "A"); !reflect.DeepEqual(got, []string{"ann@example.com"}) {
		t.Fatalf("the people of the message: %v", got)
	}

	if err := d.UpdateSenders(context.Background(), []model.SenderUpdate{{ID: idOf(t, d, boxStore, "A"), Email: "Jane.Doe@Example.com"}}); err != nil {
		t.Fatal(err)
	}
	if got := senderOf(t, d, boxStore, "A"); got != "Jane.Doe@Example.com" {
		t.Errorf("the address is stored as the scan gave it: %q", got)
	}
	if got := peopleOf(t, d, boxStore, "A"); !reflect.DeepEqual(got, []string{"ann@example.com", jane}) {
		t.Errorf("the sender joins the people, in lower case, and nobody leaves: %v", got)
	}
	if n := visibleTo(t, d, jane); n != 1 {
		t.Errorf("the sender may see the message now: %d", n)
	}
	if n := visibleTo(t, d, "ann@example.com"); n != 1 {
		t.Errorf("the recipient still may: %d", n)
	}
	// the search column is made from the sender and follows by itself
	res, err := d.Search(context.Background(), model.SearchParams{Query: "jane.doe@example.com", Scope: model.AllMail(), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 1 {
		t.Errorf("the address is searchable: %d hits", len(res.Hits))
	}
}

func TestUpdateSendersNeverReplacesASenderThatIsKnown(t *testing.T) {
	d := openIT(t)
	put(t, d, mailFrom(boxStore, "A", "Bob Roe", "bob@example.com"), mailFrom(boxStore, "B", "Jane Doe", ""))
	err := d.UpdateSenders(context.Background(), []model.SenderUpdate{
		{ID: idOf(t, d, boxStore, "A"), Email: jane}, // has a sender: untouched
		{ID: idOf(t, d, boxStore, "B"), Email: jane},
		{ID: 999999, Email: jane}, // no such message: no error
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := senderOf(t, d, boxStore, "A"); got != "bob@example.com" {
		t.Errorf("a known sender stays: %q", got)
	}
	if got := peopleOf(t, d, boxStore, "A"); strings.Contains(strings.Join(got, ","), jane) {
		t.Errorf("and so do its people: %v", got)
	}
	if got := senderOf(t, d, boxStore, "B"); got != jane {
		t.Errorf("a missing sender is filled in: %q", got)
	}
	if err := d.UpdateSenders(context.Background(), nil); err != nil {
		t.Errorf("nothing to do is not an error: %v", err)
	}
}

func TestUpdateSendersKeepsTheTextOfTheMessage(t *testing.T) {
	d := openIT(t)
	m := mailFrom(boxStore, "A", "Jane Doe", "")
	m.Body = "the text of the mail"
	put(t, d, m)
	before, _ := d.Message(context.Background(), idOf(t, d, boxStore, "A"), model.AllMail())
	if err := d.UpdateSenders(context.Background(), []model.SenderUpdate{{ID: before.ID, Email: jane}}); err != nil {
		t.Fatal(err)
	}
	after, _ := d.Message(context.Background(), before.ID, model.AllMail())
	if after.Body != before.Body || after.Subject != before.Subject || after.SenderName != before.SenderName || !after.ReceivedAt.Equal(before.ReceivedAt) ||
		!reflect.DeepEqual(after.RecipientList, before.RecipientList) {
		t.Errorf("only the address changes:\nbefore %+v\nafter  %+v", before, after)
	}
}

// ---- FixSenders ----

func seedForFix(t *testing.T, d *DB) {
	t.Helper()
	put(t, d,
		mailFrom(boxStore, "B1", "Jane Doe", jane),             // the owner's address, with the name it goes by
		mailFrom(boxStore, "B2", "Jane Doe", ""),               // the owner's name, no address
		mailFrom(boxStore, "B3", "Bob Roe", "bob@example.com"), // has an address
		mailFrom(pstA, "P1", "jane doe ", ""),                  // the owner's name in another case, with a blank
		mailFrom(pstA, "P2", "JANE DOE", ""),
		mailFrom(pstA, "P3", "Tanaka Hiro", ""), // not the owner
		mailFrom(pstA, "P4", "Tanaka Hiro", ""),
		mailFrom(pstA, "P5", "", ""), // no name at all
		mailFrom(pstB, "Q1", "Jane Doe", ""),
	)
}

func TestFixSendersReportsWhatItWouldDoAndChangesNothing(t *testing.T) {
	d := openIT(t)
	seedForFix(t, d)

	rep := fix(t, d, jane, false, false)
	if rep.Messages != 9 || rep.NoAddress != 7 || rep.OwnName != 4 || rep.OtherName != 3 || rep.Fix != 4 || rep.Fixed != 0 {
		t.Errorf("the numbers: %+v", rep)
	}
	if rep.ByStore[boxStore] != 1 || rep.ByStore[pstA] != 5 || rep.ByStore[pstB] != 1 || len(rep.ByStore) != 3 {
		t.Errorf("by store: %v", rep.ByStore)
	}
	want := []model.NameCount{{Name: "Tanaka Hiro", N: 2}, {Name: "", N: 1}}
	if !reflect.DeepEqual(rep.OtherNames, want) {
		t.Errorf("the other names: %+v, want %+v", rep.OtherNames, want)
	}
	for _, e := range []string{"B2"} {
		if got := senderOf(t, d, boxStore, e); got != "" {
			t.Errorf("a report changes nothing: %s has %q", e, got)
		}
	}
	if got := senderOf(t, d, pstA, "P3"); got != "" {
		t.Errorf("a report changes nothing: %q", got)
	}
}

func TestFixSendersGivesTheOwnersAddressToTheMessagesWithTheOwnersName(t *testing.T) {
	d := openIT(t)
	seedForFix(t, d)

	rep := fix(t, d, jane, true, false)
	if rep.Fix != 4 || rep.Fixed != 4 {
		t.Fatalf("the numbers: %+v", rep)
	}
	for _, c := range []struct{ store, entry, want string }{
		{boxStore, "B2", jane}, {pstA, "P1", jane}, {pstA, "P2", jane}, {pstB, "Q1", jane}, // the owner's name, any case, any store
		{pstA, "P3", ""}, {pstA, "P4", ""}, {pstA, "P5", ""}, // somebody else, or nobody: left alone
		{boxStore, "B1", jane}, {boxStore, "B3", "bob@example.com"}, // had an address
	} {
		if got := senderOf(t, d, c.store, c.entry); got != c.want {
			t.Errorf("%s %s: sender %q, want %q", c.store, c.entry, got, c.want)
		}
	}
	if got := peopleOf(t, d, pstA, "P1"); !reflect.DeepEqual(got, []string{"ann@example.com", jane}) {
		t.Errorf("the owner is one of the people of a changed message: %v", got)
	}
	if got := peopleOf(t, d, pstA, "P3"); !reflect.DeepEqual(got, []string{"ann@example.com"}) {
		t.Errorf("and of no other: %v", got)
	}
	if n := visibleTo(t, d, jane); n != 5 { // B1 had it already, B2, P1, P2 and Q1 now
		t.Errorf("the mail the owner may see: %d", n)
	}

	// a second run has nothing left for the owner's name; the other names are still reported
	rep = fix(t, d, jane, true, false)
	if rep.Fix != 0 || rep.Fixed != 0 || rep.NoAddress != 3 || rep.OwnName != 0 || rep.OtherName != 3 {
		t.Errorf("the second run: %+v", rep)
	}
}

func TestFixSendersWithAllGivesTheAddressToEveryMessageWithoutOne(t *testing.T) {
	d := openIT(t)
	seedForFix(t, d)

	rep := fix(t, d, jane, true, true)
	if rep.Fix != 7 || rep.Fixed != 7 || rep.NoAddress != 7 {
		t.Fatalf("the numbers: %+v", rep)
	}
	for _, c := range []struct{ store, entry string }{{boxStore, "B2"}, {pstA, "P3"}, {pstA, "P5"}, {pstB, "Q1"}} {
		if got := senderOf(t, d, c.store, c.entry); got != jane {
			t.Errorf("%s %s: sender %q", c.store, c.entry, got)
		}
	}
	if got := senderOf(t, d, boxStore, "B3"); got != "bob@example.com" {
		t.Errorf("an address that is there is never replaced: %q", got)
	}
	if rep = fix(t, d, jane, true, true); rep.NoAddress != 0 || rep.Fix != 0 {
		t.Errorf("nothing is left: %+v", rep)
	}
}

func TestFixSendersTakesTheOwnersAddressInAnyCase(t *testing.T) {
	d := openIT(t)
	seedForFix(t, d)
	if rep := fix(t, d, "  Jane.Doe@EXAMPLE.com ", true, false); rep.Fixed != 4 {
		t.Errorf("%+v", rep)
	}
	if got := senderOf(t, d, boxStore, "B2"); got != jane {
		t.Errorf("the address is stored in lower case: %q", got)
	}
}

func TestFixSendersRefusesWhatIsNoAddress(t *testing.T) {
	d := openIT(t)
	seedForFix(t, d)
	for _, bad := range []string{"", "-", "jane", "a@b@c", "jane doe@example.com"} {
		if _, err := d.FixSenders(context.Background(), bad, true, true); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
	if got := senderOf(t, d, boxStore, "B2"); got != "" {
		t.Errorf("nothing was changed: %q", got)
	}
}

func TestFixSendersListsTheMostFrequentOtherNamesOnly(t *testing.T) {
	d := openIT(t)
	put(t, d, mailFrom(boxStore, "B1", "Jane Doe", jane))
	var msgs []model.Message
	for i := 0; i < 12; i++ { // twelve names, the first one the most frequent, then the others by name
		name := string(rune('A'+i)) + " Person"
		n := 1
		if i == 5 {
			n = 3
		}
		for j := 0; j < n; j++ {
			msgs = append(msgs, mailFrom(pstA, name[:1]+string(rune('0'+j)), name, ""))
		}
	}
	put(t, d, msgs...)
	rep := fix(t, d, jane, false, false)
	if rep.OtherName != 14 || len(rep.OtherNames) != otherNamesShown {
		t.Fatalf("%+v", rep)
	}
	if rep.OtherNames[0] != (model.NameCount{Name: "F Person", N: 3}) || rep.OtherNames[1].Name != "A Person" || rep.OtherNames[2].Name != "B Person" {
		t.Errorf("the most frequent first, then by name: %+v", rep.OtherNames)
	}
}

func TestFixSendersOnAnIndexWithoutTheOwnersNameFixesNothingWithoutAll(t *testing.T) {
	d := openIT(t)
	put(t, d, mailFrom(pstA, "P1", "Jane Doe", ""), mailFrom(pstA, "P2", "Bob Roe", ""))
	rep := fix(t, d, jane, true, false)
	if rep.OwnName != 0 || rep.Fix != 0 || rep.Fixed != 0 || rep.OtherName != 2 {
		t.Errorf("the names the owner's address goes by come from the index; without one nothing is the owner's: %+v", rep)
	}
	if got := senderOf(t, d, pstA, "P1"); got != "" {
		t.Errorf("%q", got)
	}
}

// The transaction checks that it changed what it counted. Here a trigger keeps one of the rows from changing (a row that
// something else changed meanwhile would do the same): the numbers differ, nothing is committed, and the error says so.
func TestFixSendersChangesNothingWhenItChangedAnotherNumberOfRowsThanItCounted(t *testing.T) {
	d := openIT(t)
	seedForFix(t, d)
	for _, q := range []string{
		`CREATE FUNCTION {s}.keep_one() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF OLD.entry_id = 'P1' THEN RETURN NULL; END IF; RETURN NEW; END $$`,
		`CREATE TRIGGER keep_one BEFORE UPDATE ON {s}.message FOR EACH ROW EXECUTE FUNCTION {s}.keep_one()`,
	} {
		if _, err := d.pool.Exec(context.Background(), d.q(q)); err != nil {
			t.Fatal(err)
		}
	}
	rep, err := d.FixSenders(context.Background(), jane, true, false)
	if err == nil || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatalf("the mismatch is an error: %v", err)
	}
	if rep.Fixed != 0 {
		t.Errorf("and nothing is reported as changed: %+v", rep)
	}
	for _, c := range []struct{ store, entry string }{{boxStore, "B2"}, {pstA, "P2"}, {pstB, "Q1"}} {
		if got := senderOf(t, d, c.store, c.entry); got != "" {
			t.Errorf("%s %s was changed although the transaction did not commit: %q", c.store, c.entry, got)
		}
	}
}
