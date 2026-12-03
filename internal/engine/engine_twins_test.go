package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
)

// delivered is a mailbox in which a mail that its sender sent to a group that the sender belongs to is twice: in Sent Items,
// and 10 seconds later in the folder that it was delivered to. It has another size there (a copy has), and the same text.
// Beside it is a mail that is there once.
func delivered() *world {
	w := newWorld()
	w.folder(`me\Sent`)
	w.folder(`me\Inbox`)
	same := func(entry string) {
		w.edit(map[string]string{"s1": `me\Sent`, "d1": `me\Inbox`}[entry], entry, func(m *model.Meta) { m.Subject = "Upcoming relocation" })
		w.src.rcpts[entry] = model.Recipients{List: []model.Recipient{{Kind: model.RcptTo, Name: "Group", Address: "group@example.com"}}}
	}
	w.add(`me\Sent`, "s1", "<group@x>", 30, day(1), "Dear all, the server moves.")
	w.add(`me\Inbox`, "d1", "<group@x>", 61, day(1).Add(10*time.Second), "Dear all, the server moves.")
	same("s1")
	same("d1")
	w.add(`me\Inbox`, "o1", "<other@x>", 50, day(2), "only here")
	return w
}

func (w *world) fetchedCount(entry string) int {
	n := 0
	for _, e := range w.src.fetched {
		if e == entry {
			n++
		}
	}
	return n
}

func TestAMailThatWasDeliveredToItsSenderIsIndexedOnce(t *testing.T) {
	w := delivered()
	r := w.mustRun(t, skipping())
	if r.Added != 2 || r.Duplicates != 1 || w.row("s1") == nil || w.row("d1") != nil || w.row("o1") == nil {
		t.Errorf("the copy that arrived first is indexed, the one delivered later is not: %+v rows=%d", r, len(w.db.rows))
	}
	if w.fetchedCount("o1") != 1 || w.fetchedCount("d1") != 1 || w.fetchedCount("s1") != 2 {
		t.Errorf("only the two of the mail are read twice (to compare, and to store), and the one that is left out only once: %v", w.src.fetched)
	}

	// the next run decides the same, and stores nothing new: the mail is in Outlook still
	r = w.mustRun(t, skipping())
	if r.Added != 0 || r.Duplicates != 1 || len(w.db.rows) != 2 || w.row("d1") != nil {
		t.Errorf("the second run: %+v rows=%d", r, len(w.db.rows))
	}
}

func TestTheCopyThatArrivedFirstKeepsTheMailWhateverTheOrderOfTheScan(t *testing.T) {
	w := delivered()
	items := w.src.items[`me\Inbox`]
	w.src.items[`me\Inbox`] = []model.Meta{items[1], items[0]} // the other mail first
	w.src.folders[mailbox][0], w.src.folders[mailbox][1] = w.src.folders[mailbox][1], w.src.folders[mailbox][0]
	if r := w.mustRun(t, skipping()); r.Duplicates != 1 || w.row("s1") == nil || w.row("d1") != nil {
		t.Errorf("the Inbox is scanned before Sent Items: %+v", r)
	}

	// the same second: exactly one of them is indexed
	w = delivered()
	w.edit(`me\Inbox`, "d1", func(m *model.Meta) { m.ReceivedAt = day(1).Add(300 * time.Millisecond) })
	if r := w.mustRun(t, skipping()); r.Duplicates != 1 || (w.row("s1") == nil) == (w.row("d1") == nil) {
		t.Errorf("one of two that arrived in the same second: %+v", r)
	}
}

func TestTheDeliveredCopyIsLeftOutWhenTheIndexHoldsTheSentOne(t *testing.T) {
	w := delivered()
	delivered := w.src.items[`me\Inbox`]
	w.src.items[`me\Inbox`] = delivered[1:] // not delivered yet: the first run has the sent copy and the other mail
	w.mustRun(t, skipping())
	if w.row("s1") == nil || w.row("d1") != nil {
		t.Fatal("setup")
	}
	w.src.items[`me\Inbox`] = delivered // it arrives
	w.src.fetched = nil
	r := w.mustRun(t, skipping())
	if r.Added != 0 || r.Duplicates != 1 || w.row("d1") != nil || len(w.db.rows) != 2 {
		t.Errorf("a copy of a mail that the index holds: %+v rows=%d", r, len(w.db.rows))
	}
	if w.fetchedCount("d1") != 1 || w.fetchedCount("s1") != 0 {
		t.Errorf("its text is read, to be compared with the text in the index, and nothing else: %v", w.src.fetched)
	}
}

func TestTheSentCopyIsIndexedWhenTheIndexHoldsOnlyTheDeliveredOne(t *testing.T) {
	w := delivered()
	sent := w.src.items[`me\Sent`]
	w.src.items[`me\Sent`] = nil // the sent copy is not in the folder that was scanned
	w.mustRun(t, skipping())
	if w.row("d1") == nil || w.row("s1") != nil {
		t.Fatal("setup")
	}
	w.src.items[`me\Sent`] = sent
	r := w.mustRun(t, skipping())
	if r.Added != 1 || r.Duplicates != 0 || w.row("s1") == nil || w.row("d1") == nil {
		t.Errorf("the mail that arrived first is not the copy of one that came later: both are indexed, and maillens dedupe keeps the first: %+v", r)
	}
	if got := w.db.twinCalls; got < 2 {
		t.Errorf("it was asked: %d", got)
	}
}

func TestAnotherTextIsAnotherMailEvenWithTheSameMessageID(t *testing.T) {
	w := delivered()
	w.src.content["d1"] = model.Content{Body: "Dear all, the server moves. Another text."}
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || r.Added != 3 || w.row("d1") == nil || w.row("s1") == nil {
		t.Errorf("a sender that reuses a Message-ID does not get two mails merged: %+v", r)
	}
	// and with the first of them in the index already
	w = delivered()
	d := w.src.items[`me\Inbox`]
	w.src.items[`me\Inbox`] = d[1:]
	w.mustRun(t, skipping())
	w.src.items[`me\Inbox`] = d
	w.src.content["d1"] = model.Content{Body: "something else"}
	if r := w.mustRun(t, skipping()); r.Duplicates != 0 || r.Added != 1 || w.row("d1") == nil {
		t.Errorf("%+v", r)
	}
}

func TestAnotherSubjectOrAnotherMessageIDIsAnotherMail(t *testing.T) {
	for name, edit := range map[string]func(*model.Meta){
		"another subject":    func(m *model.Meta) { m.Subject = "Upcoming relocation (2)" },
		"another Message-ID": func(m *model.Meta) { m.InternetMessageID = "<else@x>" },
		"no Message-ID":      func(m *model.Meta) { m.InternetMessageID = "" },
		"no time":            func(m *model.Meta) { m.ReceivedAt = time.Time{} },
	} {
		w := delivered()
		w.edit(`me\Inbox`, "d1", edit)
		if r := w.mustRun(t, skipping()); r.Duplicates != 0 || w.row("d1") == nil {
			t.Errorf("%s: %+v", name, r)
		}
	}
}

func TestAnItemWhoseTextCannotBeReadIsIndexed(t *testing.T) {
	w := delivered()
	w.src.fetchErr["d1"] = errors.New("the item cannot be opened")
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || w.row("d1") == nil || w.row("s1") == nil || r.Failed != 1 {
		t.Errorf("a copy in the index is a nuisance, a mail that is missing is a loss: %+v", r)
	}
}

func TestAFailedQuestionAboutTwinsIndexesTheItems(t *testing.T) {
	w := delivered()
	w.db.twinErr = context.DeadlineExceeded
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || r.Added != 3 || w.row("d1") == nil {
		t.Errorf("%+v", r)
	}
}

func TestSecondCopiesAreNotLeftOutWhenSkippingIsSwitchedOff(t *testing.T) {
	w := delivered()
	r := w.mustRun(t, opts())
	if r.Duplicates != 0 || r.Added != 3 || w.row("d1") == nil || w.db.twinCalls != 0 || w.fetchedCount("d1") != 1 {
		t.Errorf("every item is indexed and nothing is asked: %+v asked=%d fetched=%v", r, w.db.twinCalls, w.src.fetched)
	}
}

func TestWhatTheIndexHoldsAlreadyIsNeverLeftOutOrRemovedAsATwin(t *testing.T) {
	w := delivered()
	w.mustRun(t, opts()) // both are in the index
	w.src.fetched = nil
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || r.Deleted != 0 || w.row("s1") == nil || w.row("d1") == nil {
		t.Errorf("only maillens dedupe removes a copy: %+v", r)
	}
	if w.fetchedCount("d1")+w.fetchedCount("s1") != 0 {
		t.Errorf("a stored message is not even asked about: %v", w.src.fetched)
	}
}

func TestAnItemIsOnlyLeftOutForAMailThatIsReadCompletely(t *testing.T) {
	w := delivered()
	items := w.src.items[`me\Inbox`]
	w.src.items[`me\Inbox`] = items[1:]
	delete(w.src.rcpts, "s1")
	w.src.rcptErr["s1"] = context.DeadlineExceeded // the recipients of the sent copy cannot be read
	w.mustRun(t, skipping())
	w.src.items[`me\Inbox`] = items
	if r := w.mustRun(t, skipping()); r.Duplicates != 0 || w.row("d1") == nil {
		t.Errorf("the sent copy is stored without its recipients, so it does not keep the mail yet: %+v", r)
	}
}

func TestTheDeliveredCopyIsIndexedWhenTheSentOneIsGone(t *testing.T) {
	w := delivered()
	w.mustRun(t, skipping())
	if w.row("d1") != nil {
		t.Fatal("setup")
	}
	w.remove(`me\Sent`, "s1") // deleted in Outlook: the index follows
	r := w.mustRun(t, skipping())
	// the plan is made before the deletions are applied, so the delivered copy waits for the next run (the next complete scan)
	if r.Deleted != 1 || w.row("s1") != nil {
		t.Fatalf("setup: %+v", r)
	}
	r = w.mustRun(t, skipping())
	if r.Added != 1 || r.Duplicates != 0 || w.row("d1") == nil {
		t.Errorf("the mail that is left takes over: %+v", r)
	}
}

func TestACopyInADataFileWithAnotherTimeIsLeftOutWhenTheMailboxHoldsTheMail(t *testing.T) {
	w := twins()
	w.edit(`Old\Inbox`, "p1", func(m *model.Meta) { m.ReceivedAt = m.ReceivedAt.Add(45 * time.Second) }) // not the same second: not what 0.1.7 matched
	w.src.content["p1"] = model.Content{Body: "the report"}                                              // the same text
	r := w.mustRun(t, skipping())
	if r.Duplicates != 1 || w.pst("p1") != nil || w.row("e1") == nil || w.pst("p2") == nil {
		t.Errorf("the same Message-ID, subject and text, another time: %+v", r)
	}
	w = twins()
	w.edit(`Old\Inbox`, "p1", func(m *model.Meta) { m.ReceivedAt = m.ReceivedAt.Add(45 * time.Second) })
	if r := w.mustRun(t, skipping()); r.Duplicates != 0 || w.pst("p1") == nil {
		t.Errorf("another text: %+v", r)
	}
}

func TestAnItemOfTheMailboxIsNotLeftOutForAMessageOfADataFile(t *testing.T) {
	w := twins()
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.ReceivedAt = m.ReceivedAt.Add(time.Hour) }) // later than the copy
	w.src.content["p1"] = model.Content{Body: "the report"}
	o := skipping()
	o.StoreFilter = "pst"
	w.mustRun(t, o)
	o.StoreFilter = ""
	if r := w.mustRun(t, o); r.Added != 1 || w.row("e1") == nil || w.pst("p1") == nil {
		t.Errorf("the mailbox keeps its mail, whatever the data file holds: %+v", r)
	}
}

func TestTwinsDoNotUseUpTheLimitAndAreNotReadByTheDryRunForNothing(t *testing.T) {
	w := delivered()
	o := skipping()
	o.Limit = 2 // the sent copy and the other mail: the delivered copy costs nothing
	r := w.mustRun(t, o)
	if r.Added != 2 || r.Duplicates != 1 || w.row("o1") == nil || w.row("s1") == nil {
		t.Errorf("%+v fetched=%v", r, w.src.fetched)
	}

	w = delivered()
	o = skipping()
	o.DryRun = true
	r = w.mustRun(t, o)
	if r.Duplicates != 1 || r.Added != 0 || len(w.db.rows) != 0 {
		t.Errorf("the dry run counts the copy and stores nothing: %+v rows=%d", r, len(w.db.rows))
	}
}

func TestThreeDeliveriesOfAMailAreIndexedOnce(t *testing.T) {
	w := delivered()
	w.folder(`me\Archive`)
	w.add(`me\Archive`, "a1", "<group@x>", 62, day(1).Add(25*time.Second), "Dear all, the server moves.")
	w.edit(`me\Archive`, "a1", func(m *model.Meta) { m.Subject = "Upcoming relocation" })
	w.src.rcpts["a1"] = w.src.rcpts["d1"]
	r := w.mustRun(t, skipping())
	if r.Duplicates != 2 || r.Added != 2 || w.row("s1") == nil || w.row("d1") != nil || w.row("a1") != nil {
		t.Errorf("%+v", r)
	}
	if !strings.Contains(strings.Join(w.src.fetched, ","), "a1") {
		t.Errorf("the text of every copy is compared with the first: %v", w.src.fetched)
	}
}

func TestALongTextIsComparedAsItIsStored(t *testing.T) {
	long := strings.Repeat("Dear all, the server moves. ", 100) // longer than the 1000 characters that opts() keeps
	w := delivered()
	items := w.src.items[`me\Inbox`]
	w.src.items[`me\Inbox`] = items[1:]
	w.src.content["s1"] = model.Content{Body: long}
	w.src.content["d1"] = model.Content{Body: long}
	w.mustRun(t, skipping())
	if w.row("s1") == nil || !w.row("s1").m.BodyTruncated {
		t.Fatal("setup: the text is stored cut")
	}
	w.src.items[`me\Inbox`] = items
	if r := w.mustRun(t, skipping()); r.Duplicates != 1 || w.row("d1") != nil {
		t.Errorf("the text of the item is cut as it is when it is stored, and then compared: %+v", r)
	}
}

func TestTheSubjectIsComparedByItsFirst255Characters(t *testing.T) {
	w := delivered()
	long := strings.Repeat("Upcoming relocation of the server. ", 10) // 350 characters
	w.edit(`me\Sent`, "s1", func(m *model.Meta) { m.Subject = long })
	w.edit(`me\Inbox`, "d1", func(m *model.Meta) { m.Subject = long[:300] }) // the scan cuts at 255; the item may be cut at another place
	if r := w.mustRun(t, skipping()); r.Duplicates != 1 || w.row("d1") != nil {
		t.Errorf("the first 255 characters decide: %+v", r)
	}
}

func TestACopyOfAMailboxMailAndASecondDeliveryAreBothCounted(t *testing.T) {
	w := twins() // p1 is a copy of the mailbox's e1 by the strict key of 0.1.7
	w.src.rcpts["p3"] = model.Recipients{List: []model.Recipient{{Kind: model.RcptTo, Name: "Ann", Address: "ann@example.com"}}}
	w.add(`Old\Inbox`, "p3", "<report@x>", 140, day(1).Add(30*time.Second), "the report, copied") // the same mail, another time
	w.edit(`Old\Inbox`, "p3", func(m *model.Meta) { m.Subject = "Quarterly report" })
	w.src.content["p1"] = model.Content{Body: "the report"}
	w.src.content["p3"] = model.Content{Body: "the report"}
	w.src.content["e1"] = model.Content{Body: "the report"}
	r := w.mustRun(t, skipping())
	if r.Duplicates != 2 || w.pst("p1") != nil || w.pst("p3") != nil || w.pst("p2") == nil || w.row("e1") == nil {
		t.Errorf("both kinds of copies are left out, and both are counted: %+v", r)
	}
}

func TestAnItemThatCannotBeReadIsNotTheTwinOfAMailWithoutText(t *testing.T) {
	w := delivered()
	w.src.content["s1"] = model.Content{Body: ""}
	w.src.content["d1"] = model.Content{Body: ""}
	w.src.fetchErr["d1"] = errors.New("the item cannot be opened") // no text, but not because the mail has none
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || w.row("d1") == nil || w.row("s1") == nil {
		t.Errorf("%+v", r)
	}

	// the same when the mail that holds it is in the index already
	w = delivered()
	items := w.src.items[`me\Inbox`]
	w.src.items[`me\Inbox`] = items[1:]
	w.src.content["s1"] = model.Content{Body: ""}
	w.mustRun(t, skipping())
	w.src.items[`me\Inbox`] = items
	w.src.fetchErr["d1"] = errors.New("the item cannot be opened")
	if r := w.mustRun(t, skipping()); r.Duplicates != 0 || w.row("d1") == nil {
		t.Errorf("%+v", r)
	}
}

func TestAStoredCopyIsReadAgainWhenItsSizeChangesAndIsNotLeftOut(t *testing.T) {
	w := delivered()
	w.mustRun(t, opts()) // both are in the index
	w.edit(`me\Inbox`, "d1", func(m *model.Meta) { m.SizeBytes += 20000 })
	w.src.fetched = nil
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || r.Updated != 1 || w.fetchedCount("d1") != 1 || w.row("d1") == nil {
		t.Errorf("what is stored is not a new item, so it is not left out: %+v fetched=%v", r, w.src.fetched)
	}
}
