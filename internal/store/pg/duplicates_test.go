package pg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
)

// These tests need the scratch PostgreSQL of pg_integration_test.go (MAILLENS_TEST_PG).

const (
	boxStore  = "mailbox:test"
	pstA      = `pst:d:\mail\a.pst`
	pstB      = `pst:d:\mail\b.pst`
	pstZ      = `pst:d:\mail\z.pst`
	reportMID = "<report@example.com>"
)

// mailIn is a mail as one store holds it. The same mail has the same Message-ID, time of delivery and subject in every
// store; a copy has another size and its own entry id. A message is read completely: its recipients are known.
func mailIn(store, entry, mid, subject string, received time.Time) model.Message {
	m := msg(entry, store+`\Inbox`, subject, "the text of "+mid+" in "+entry, received)
	m.StoreKey, m.InternetMessageID = store, mid
	m.SenderEmail = "bob@example.com"
	m.RecipientsRead = true
	m.Recipients = []model.Recipient{{Kind: model.RcptTo, Name: "Ann", Address: "ann@example.com"}}
	return m
}

func put(t *testing.T, d *DB, msgs ...model.Message) {
	t.Helper()
	if err := d.Upsert(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}
}

// finished marks what the passes of the sync mark for the messages of a store, so that they count as read completely
// whether or not Outlook still has them.
func finished(t *testing.T, d *DB, store string) {
	t.Helper()
	if _, err := d.pool.Exec(context.Background(), d.q(`UPDATE {s}.message SET content_done_at = now(), attachments_done_at = now() WHERE store_key = $1`), store); err != nil {
		t.Fatal(err)
	}
}

func idOf(t *testing.T, d *DB, store, entry string) int64 {
	t.Helper()
	k, err := d.Known(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := k[entry]; !ok {
		t.Fatalf("%s %s is not stored", store, entry)
	}
	return k[entry].ID
}

// held lists the entry ids of the stored messages of a store.
func held(t *testing.T, d *DB, store string) string {
	t.Helper()
	k, err := d.Known(context.Background(), store)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for e := range k {
		out = append(out, e)
	}
	if len(out) == 2 && out[0] > out[1] {
		out[0], out[1] = out[1], out[0]
	}
	return strings.Join(out, ",")
}

func dup(t *testing.T, d *DB, apply bool) model.DuplicateReport {
	t.Helper()
	rep, err := d.Duplicates(context.Background(), apply, nil)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestTheMailboxKeepsTheMailAndTheCopyInADataFileGoes(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	put(t, d, mailIn(boxStore, "M1", reportMID, "Quarterly report", when), mailIn(pstA, "P1", reportMID, "Quarterly report", when),
		mailIn(pstA, "P2", "<only@example.com>", "Only in the data file", when), mailIn(boxStore, "M3", "<only-box@example.com>", "Only in the mailbox", when))
	finished(t, d, pstA)

	rep := dup(t, d, false)
	if rep.Messages != 4 || rep.Remove != 1 || rep.RemoveBy[pstA] != 1 || len(rep.RemoveBy) != 1 || rep.HeldBack != 0 || rep.Removed != 0 {
		t.Errorf("the report: %+v", rep)
	}
	if held(t, d, pstA) != "P1,P2" {
		t.Errorf("a report removes nothing: %s", held(t, d, pstA))
	}

	rep = dup(t, d, true)
	if rep.Removed != 1 || held(t, d, pstA) != "P2" || held(t, d, boxStore) != "M1,M3" {
		t.Errorf("only the copy goes: %+v pst=%s box=%s", rep, held(t, d, pstA), held(t, d, boxStore))
	}
	if rep = dup(t, d, true); rep.Remove != 0 || rep.Removed != 0 || rep.Messages != 3 {
		t.Errorf("a second removal finds nothing: %+v", rep)
	}
}

func TestOfTwoDataFilesTheOneIndexedFirstKeepsTheMail(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	// pstZ sorts last by name and was indexed first: the order of the ids decides, not the name
	put(t, d, mailIn(pstZ, "Z1", reportMID, "Quarterly report", when))
	put(t, d, mailIn(pstA, "A1", reportMID, "Quarterly report", when))
	put(t, d, mailIn(pstB, "B1", reportMID, "Quarterly report", when))
	finished(t, d, pstZ)
	finished(t, d, pstA)
	finished(t, d, pstB)

	rep := dup(t, d, true)
	if rep.Remove != 2 || rep.Removed != 2 || rep.RemoveBy[pstA] != 1 || rep.RemoveBy[pstB] != 1 || held(t, d, pstZ) != "Z1" {
		t.Errorf("%+v z=%s a=%s b=%s", rep, held(t, d, pstZ), held(t, d, pstA), held(t, d, pstB))
	}
}

func TestAMailInTheMailboxBeatsEveryDataFileWhateverTheOrder(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	put(t, d, mailIn(pstA, "A1", reportMID, "Quarterly report", when)) // indexed first
	put(t, d, mailIn(boxStore, "M1", reportMID, "Quarterly report", when))
	finished(t, d, pstA)
	rep := dup(t, d, true)
	if rep.Removed != 1 || held(t, d, pstA) != "" || held(t, d, boxStore) != "M1" {
		t.Errorf("%+v", rep)
	}
}

func TestMessagesOfOneStoreAreNeverCopiesOfEachOther(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	// filed in two folders on purpose, in the mailbox and in a data file
	a, b := mailIn(boxStore, "M1", reportMID, "Quarterly report", when), mailIn(boxStore, "M2", reportMID, "Quarterly report", when)
	b.FolderPath = `box\Archive`
	c, e := mailIn(pstA, "A1", "<x@example.com>", "Other", when), mailIn(pstA, "A2", "<x@example.com>", "Other", when)
	put(t, d, a, b, c, e)
	finished(t, d, pstA)
	rep := dup(t, d, true)
	if rep.Remove != 0 || rep.Removed != 0 || rep.SameStore != 2 || held(t, d, boxStore) != "M1,M2" || held(t, d, pstA) != "A1,A2" {
		t.Errorf("%+v", rep)
	}
}

func TestOnlyTheSameMailIsACopy(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	put(t, d, mailIn(boxStore, "M1", reportMID, "Quarterly report", when), mailIn(pstA, "C1", reportMID, "Quarterly report", when)) // C1: the one copy
	other := func(entry string, edit func(*model.Message)) {
		m := mailIn(pstA, entry, reportMID, "Quarterly report", when)
		edit(&m)
		put(t, d, m)
	}
	other("T", func(m *model.Message) { m.ReceivedAt = when.Add(time.Hour) })      // another time
	other("S", func(m *model.Message) { m.Subject = "Quarterly report, revised" }) // another subject
	other("I", func(m *model.Message) { m.InternetMessageID = "<other@example.com>" })
	other("N", func(m *model.Message) { m.InternetMessageID = "" }) // no Message-ID
	other("Z", func(m *model.Message) { m.ReceivedAt = time.Time{} })
	// Messages that are alike in everything but the store, and have no Message-ID, or no time of delivery: nothing tells them
	// from other mail of the same kind, so nothing is matched
	put(t, d, mailIn(boxStore, "NB", "", "No id", when), mailIn(pstA, "NP", "", "No id", when), // NP: a lookalike of NB
		mailIn(boxStore, "ZB", "<zz@example.com>", "No time", time.Time{}), mailIn(pstA, "ZP", "<zz@example.com>", "No time", time.Time{}))
	finished(t, d, pstA)

	rep := dup(t, d, false)
	// the near misses: the Message-ID of a mail of another store with another time (T), another subject (S) or no time (Z, ZP)
	// Lookalikes: the messages without a Message-ID that look like a message of another store (NP is NB's, and N is the pst's
	// own: it has the subject of M1, but M1 has a Message-ID, and a message that has one is not what a lookalike looks like)
	if rep.Remove != 1 || rep.RemoveBy[pstA] != 1 || rep.NearMisses != 4 || rep.Untouched != 6 || rep.Messages != 11 || rep.HeldBack != 0 || rep.SameStore != 0 || rep.Lookalikes != 1 {
		t.Errorf("not the same mail: %+v", rep)
	}
	if rep = dup(t, d, true); rep.Removed != 1 {
		t.Errorf("%+v", rep)
	}
	k, _ := d.Known(context.Background(), pstA)
	if _, gone := k["C1"]; gone || len(k) != 7 {
		t.Errorf("only the copy went: %d left, %v", len(k), k)
	}
}

func TestWhatMustStayStaysWhenOtherCopiesGo(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	// X: a copy that goes. Y: a copy whose mail is not read completely in the mailbox: it stays for now. Z: a mail that is
	// filed twice in the mailbox, with a copy in a data file: the copy goes, the two filings stay.
	y := mailIn(boxStore, "MY", "<y@example.com>", "Held back", when)
	y.RecipientsRead, y.Recipients = false, nil
	z2 := mailIn(boxStore, "MZ2", "<z@example.com>", "Filed twice", when)
	z2.FolderPath = `box\Archive`
	put(t, d,
		mailIn(boxStore, "MX", "<x@example.com>", "Goes", when), mailIn(pstA, "AX", "<x@example.com>", "Goes", when),
		y, mailIn(pstA, "AY", "<y@example.com>", "Held back", when),
		mailIn(boxStore, "MZ", "<z@example.com>", "Filed twice", when), z2, mailIn(pstA, "AZ", "<z@example.com>", "Filed twice", when))
	finished(t, d, pstA)

	rep := dup(t, d, true)
	if rep.Remove != 2 || rep.Removed != 2 || rep.HeldBack != 1 || rep.SameStore != 1 {
		t.Errorf("%+v", rep)
	}
	if held(t, d, pstA) != "AY" {
		t.Errorf("the copy that has no complete twin stays: %s", held(t, d, pstA))
	}
	if k, _ := d.Known(context.Background(), boxStore); len(k) != 4 {
		t.Errorf("nothing of the mailbox went: %v", k)
	}
}

func TestACopyIsMatchedByTheSecondAndByTheFirst255CharactersOfTheSubject(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	long := strings.Repeat("Ünïcode subject ", 30) // more than 255 characters
	box := mailIn(boxStore, "M1", reportMID, long, when.Add(200*time.Millisecond))
	pst := mailIn(pstA, "A1", reportMID, string([]rune(long)[:255]), when) // the scan cuts at 255 characters
	put(t, d, box, pst)
	finished(t, d, pstA)
	if rep := dup(t, d, true); rep.Removed != 1 {
		t.Errorf("a fraction of a second, and a subject that the scan cut: %+v", rep)
	}
}

func TestACopyStaysWhileTheMessageThatWouldKeepTheMailIsNotReadCompletely(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	box := mailIn(boxStore, "M1", reportMID, "Quarterly report", when)
	box.RecipientsRead, box.Recipients = false, nil // its recipients are not read yet
	put(t, d, box, mailIn(pstA, "A1", reportMID, "Quarterly report", when))
	finished(t, d, pstA)
	rep := dup(t, d, true)
	if rep.Remove != 0 || rep.HeldBack != 1 || held(t, d, pstA) != "A1" {
		t.Errorf("the mailbox message has no recipients yet: %+v", rep)
	}
	if err := d.SaveRecipients(context.Background(), idOf(t, d, boxStore, "M1"), model.RecipientsUpdate{People: []string{"bob@example.com", "ann@example.com"}}); err != nil {
		t.Fatal(err)
	}
	if rep = dup(t, d, true); rep.Removed != 1 || rep.HeldBack != 0 {
		t.Errorf("read completely: %+v", rep)
	}

	// a message that could not be read keeps nothing
	d = openIT(t)
	bad := mailIn(boxStore, "M1", reportMID, "Quarterly report", when)
	bad.FetchError = "the item could not be opened"
	put(t, d, bad, mailIn(pstA, "A1", reportMID, "Quarterly report", when))
	finished(t, d, pstA)
	if rep = dup(t, d, true); rep.Removed != 0 || rep.HeldBack != 1 {
		t.Errorf("an unreadable twin: %+v", rep)
	}
}

func TestADataFileThatKeepsAMailMustHaveItsLayoutAndAttachmentsToo(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	a := mailIn(pstA, "A1", reportMID, "Quarterly report", when)
	a.HasAttachments, a.AttachmentNames = true, "report.xlsx"
	b := mailIn(pstB, "B1", reportMID, "Quarterly report", when)
	put(t, d, a, b)
	finished(t, d, pstB)
	// A1 would keep the mail (indexed first), but the pass that saves its attachments and reads its layout has not been
	// through it, and Outlook may not have the data file any more
	if rep := dup(t, d, true); rep.Remove != 0 || rep.HeldBack != 1 {
		t.Errorf("%+v", rep)
	}
	finished(t, d, pstA)
	if rep := dup(t, d, true); rep.Removed != 1 || held(t, d, pstB) != "" || held(t, d, pstA) != "A1" {
		t.Errorf("%+v", rep)
	}
}

func TestTheCopyGoesWithItsAttachmentRecordsAndTheFileStays(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	when := day(11, 20)
	box := mailIn(boxStore, "M1", reportMID, "Quarterly report", when)
	box.HasAttachments, box.AttachmentNames = true, "report.xlsx"
	pst := mailIn(pstA, "A1", reportMID, "Quarterly report", when)
	pst.HasAttachments, pst.AttachmentNames = true, "report.xlsx"
	put(t, d, box, pst)
	row := model.AttachmentRow{Position: 1, FileName: "report.xlsx", Size: 10, UID: "0123456789abcdef0123456789abcdef.xlsx", MD5: "0123456789abcdef0123456789abcdef", Type: "xlsx", State: model.AttSaved}
	for _, id := range []int64{idOf(t, d, boxStore, "M1"), idOf(t, d, pstA, "A1")} {
		if err := d.SaveAttachments(ctx, id, []model.AttachmentRow{row}); err != nil {
			t.Fatal(err)
		}
	}
	finished(t, d, pstA)
	if rep := dup(t, d, true); rep.Removed != 1 {
		t.Fatalf("%+v", rep)
	}
	var refs, files int
	if err := d.pool.QueryRow(ctx, d.q(`SELECT (SELECT count(*) FROM {s}.message_attachment), (SELECT count(*) FROM {s}.attachment)`)).Scan(&refs, &files); err != nil {
		t.Fatal(err)
	}
	if refs != 1 || files != 1 {
		t.Errorf("one message keeps its record, and the file is still known (maillens gc decides about files): %d records, %d files", refs, files)
	}
	atts, err := d.MessageAttachments(ctx, idOf(t, d, boxStore, "M1"), model.AllMail())
	if err != nil || len(atts) != 1 || atts[0].UID != row.UID {
		t.Errorf("the mail that is kept still has its attachment: %v %+v", err, atts)
	}
}

func TestTheCallerCanRefuseTheRemovalAndNothingIsRemoved(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	put(t, d, mailIn(boxStore, "M1", reportMID, "Quarterly report", when), mailIn(pstA, "A1", reportMID, "Quarterly report", when))
	finished(t, d, pstA)
	refuse := errors.New("too many")
	var seen model.DuplicateReport
	rep, err := d.Duplicates(context.Background(), true, func(r model.DuplicateReport) error { seen = r; return refuse })
	if !errors.Is(err, refuse) || rep.Removed != 0 || seen.Remove != 1 || held(t, d, pstA) != "A1" {
		t.Errorf("%v %+v %+v", err, rep, seen)
	}
	// the callback is not asked when only a report is wanted, nor when there is nothing to remove
	called := 0
	count := func(model.DuplicateReport) error { called++; return nil }
	if _, err := d.Duplicates(context.Background(), false, count); err != nil || called != 0 {
		t.Errorf("a report is not a removal: %v %d", err, called)
	}
	if _, err := d.Duplicates(context.Background(), true, count); err != nil || called != 1 || held(t, d, pstA) != "" {
		t.Errorf("%v %d", err, called)
	}
}

func TestTheMessagesOfOtherMailAreNotTouched(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	var all []model.Message
	for i := 0; i < 30; i++ {
		mid := fmt.Sprintf("<m%d@example.com>", i)
		all = append(all, mailIn(boxStore, fmt.Sprintf("M%d", i), mid, fmt.Sprintf("Mail %d", i), when.Add(time.Duration(i)*time.Minute)))
		if i%3 == 0 {
			all = append(all, mailIn(pstA, fmt.Sprintf("A%d", i), mid, fmt.Sprintf("Mail %d", i), when.Add(time.Duration(i)*time.Minute)))
		} else {
			all = append(all, mailIn(pstA, fmt.Sprintf("U%d", i), "<u"+mid[1:], fmt.Sprintf("Unique %d", i), when.Add(time.Duration(i)*time.Minute)))
		}
	}
	put(t, d, all...)
	finished(t, d, pstA)
	rep := dup(t, d, true)
	if rep.Messages != 60 || rep.Removed != 10 {
		t.Fatalf("%+v", rep)
	}
	if n := len(strings.Split(held(t, d, boxStore), ",")); n != 30 {
		t.Errorf("the mailbox keeps all of its mail: %d", n)
	}
	k, _ := d.Known(context.Background(), pstA)
	if len(k) != 20 {
		t.Errorf("the data file keeps what only it has: %d", len(k))
	}
	for e := range k {
		if strings.HasPrefix(e, "A") {
			t.Errorf("a copy is left: %s", e)
		}
	}
}

func TestWhatIsHeldElsewhereIsFoundByTheMailAndNotByTheStore(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	when := day(11, 20)
	put(t, d, mailIn(boxStore, "M1", reportMID, "Quarterly report", when))
	meta := func(entry, mid, subject string, at time.Time) model.Meta {
		return model.Meta{EntryID: entry, InternetMessageID: mid, Subject: subject, ReceivedAt: at}
	}
	items := []model.Meta{
		meta("copy", reportMID, "Quarterly report", when),
		meta("second", reportMID, "Quarterly report", when.Add(900*time.Millisecond)), // the same second
		meta("next", reportMID, "Quarterly report", when.Add(1100*time.Millisecond)),  // the next one
		meta("subject", reportMID, "Quarterly report 2", when),
		meta("time", reportMID, "Quarterly report", when.Add(time.Hour)),
		meta("id", "<else@example.com>", "Quarterly report", when),
		meta("noid", "", "Quarterly report", when),
		meta("notime", reportMID, "Quarterly report", time.Time{}),
	}
	got, err := d.HeldElsewhere(ctx, pstA, items)
	if err != nil || len(got) != 2 || !got["copy"] || !got["second"] {
		t.Errorf("only the mail itself, and what differs in less than the second: %v %v", err, got)
	}
	// the store of the message itself is not "elsewhere"
	if got, err := d.HeldElsewhere(ctx, boxStore, items[:1]); err != nil || len(got) != 0 {
		t.Errorf("a message is not a copy of itself: %v %v", err, got)
	}
}

func TestWhatIsHeldElsewhereMustBeReadCompletely(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	box := mailIn(boxStore, "M1", reportMID, "Quarterly report", when)
	box.RecipientsRead, box.Recipients = false, nil
	put(t, d, box)
	it := []model.Meta{{EntryID: "copy", InternetMessageID: reportMID, Subject: "Quarterly report", ReceivedAt: when}}
	if got, err := d.HeldElsewhere(context.Background(), pstA, it); err != nil || len(got) != 0 {
		t.Errorf("a twin without its recipients does not count: %v %v", err, got)
	}
	if err := d.SaveRecipients(context.Background(), idOf(t, d, boxStore, "M1"), model.RecipientsUpdate{People: []string{"bob@example.com"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := d.HeldElsewhere(context.Background(), pstA, it); err != nil || !got["copy"] {
		t.Errorf("%v %v", err, got)
	}

	// in a data file the layout and the attachments count as well: Outlook may let go of it any day
	put(t, d, mailIn(pstB, "B1", "<b@example.com>", "From a data file", when))
	it = []model.Meta{{EntryID: "copy", InternetMessageID: "<b@example.com>", Subject: "From a data file", ReceivedAt: when}}
	if got, err := d.HeldElsewhere(context.Background(), pstA, it); err != nil || len(got) != 0 {
		t.Errorf("%v %v", err, got)
	}
	finished(t, d, pstB)
	if got, err := d.HeldElsewhere(context.Background(), pstA, it); err != nil || !got["copy"] {
		t.Errorf("%v %v", err, got)
	}
}

func TestManyItemsAreAskedAboutInBatches(t *testing.T) {
	d := openIT(t)
	when := day(11, 20)
	var stored []model.Message
	var items []model.Meta
	for i := 0; i < 2500; i++ {
		mid := fmt.Sprintf("<n%d@example.com>", i)
		at := when.Add(time.Duration(i) * time.Second)
		if i%2 == 0 {
			stored = append(stored, mailIn(boxStore, fmt.Sprintf("M%d", i), mid, "Mail", at))
		}
		items = append(items, model.Meta{EntryID: fmt.Sprintf("P%d", i), InternetMessageID: mid, Subject: "Mail", ReceivedAt: at})
	}
	for len(stored) > 0 {
		n := min(500, len(stored))
		put(t, d, stored[:n]...)
		stored = stored[n:]
	}
	got, err := d.HeldElsewhere(context.Background(), pstA, items)
	if err != nil || len(got) != 1250 || !got["P0"] || got["P1"] || !got["P2498"] {
		t.Errorf("%v: %d found", err, len(got))
	}
}
