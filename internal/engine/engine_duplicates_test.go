package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/source"
)

// HeldElsewhere is the rule of internal/store/pg/duplicates.go on the fake rows: the same Message-ID, the same time of
// delivery to the second, the same first 255 characters of the subject, in another store, and read completely.
func (d *fakeDB) HeldElsewhere(_ context.Context, storeKey string, items []model.Meta) (map[string]bool, error) {
	d.heldCalls++
	if d.heldErr != nil {
		return nil, d.heldErr
	}
	out := map[string]bool{}
	for _, it := range items {
		if it.InternetMessageID == "" || it.ReceivedAt.IsZero() {
			continue
		}
		for _, r := range d.rows {
			m := r.m
			live := strings.HasPrefix(m.StoreKey, "mailbox:")
			complete := m.FetchError == "" && r.rcptDone && (live || (r.contentDone && (!m.HasAttachments || r.attDone)))
			if m.StoreKey != storeKey && m.InternetMessageID == it.InternetMessageID && m.ReceivedAt.Truncate(time.Second).Equal(it.ReceivedAt.Truncate(time.Second)) &&
				firstChars(m.Subject, 255) == firstChars(it.Subject, 255) && complete {
				out[it.EntryID] = true
			}
		}
	}
	return out, nil
}

// HeldAsTwin is the rule of internal/store/pg/duplicates.go on the fake rows: the same Message-ID and subject, the same text
// when the item carries it, a message that is read completely and ranks before the item (the mailbox, then the one that
// arrived first to the second, and a stored message before an item of the same rank).
func (d *fakeDB) HeldAsTwin(_ context.Context, storeKey string, items []model.Twin) (map[string]bool, error) {
	d.twinCalls++
	if d.twinErr != nil {
		return nil, d.twinErr
	}
	out := map[string]bool{}
	itemLive := strings.HasPrefix(storeKey, "mailbox:")
	for _, it := range items {
		if it.InternetMessageID == "" || it.ReceivedAt.IsZero() {
			continue
		}
		for _, r := range d.rows {
			m := r.m
			live := strings.HasPrefix(m.StoreKey, "mailbox:")
			complete := m.FetchError == "" && r.rcptDone && (live || (r.contentDone && (!m.HasAttachments || r.attDone)))
			if m.StoreKey == storeKey && m.EntryID == it.EntryID || m.InternetMessageID != it.InternetMessageID || m.ReceivedAt.IsZero() ||
				firstChars(m.Subject, 255) != firstChars(it.Subject, 255) || !complete || it.WithBody && m.Body != it.Body {
				continue
			}
			before := live == itemLive && !m.ReceivedAt.Truncate(time.Second).After(it.ReceivedAt.Truncate(time.Second)) || live && !itemLive
			if before {
				out[it.EntryID] = true
			}
		}
	}
	return out, nil
}

func firstChars(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

const pstKey = `pst:d:\mail\old.pst`

// pst is the stored message of an item of the data file.
func (w *world) pst(entry string) *fakeRow { return w.db.rows[rowKey(pstKey, entry)] }

// twins is a mailbox with one mail that was copied into a data file, and a mail that only the data file has.
func twins() *world {
	w := newWorld()
	w.src.stores = append(w.src.stores, source.Store{Key: pstKey, Kind: "pst", DisplayName: "Old"})
	w.folder(`me\Inbox`)
	w.folderIn(pstKey, `Old\Inbox`)
	w.add(`me\Inbox`, "e1", "<report@x>", 100, day(1), "the report")
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.Subject = "Quarterly report" })
	w.src.rcpts["e1"] = model.Recipients{List: []model.Recipient{{Kind: model.RcptTo, Name: "Ann", Address: "ann@example.com"}}}
	w.add(`Old\Inbox`, "p1", "<report@x>", 130, day(1), "the report, copied") // a copy has another size
	w.edit(`Old\Inbox`, "p1", func(m *model.Meta) { m.Subject = "Quarterly report" })
	w.add(`Old\Inbox`, "p2", "<only@x>", 50, day(2), "only here")
	return w
}

func skipping() Options {
	o := opts()
	o.SkipDuplicates = true
	return o
}

func TestACopyInADataFileIsNotIndexedWhenTheMailboxHoldsTheMail(t *testing.T) {
	w := twins()
	r := w.mustRun(t, skipping())
	if r.Added != 2 || r.Duplicates != 1 || w.row("e1") == nil || w.pst("p1") != nil || w.pst("p2") == nil {
		t.Errorf("the copy is left out, the mail only the data file has is not: %+v rows=%d", r, len(w.db.rows))
	}
	if strings.Contains(strings.Join(w.src.fetched, ","), "p1") {
		t.Errorf("a copy is not even read: %v", w.src.fetched)
	}

	// the next run decides the same, and stores nothing new
	w.src.fetched = nil
	r = w.mustRun(t, skipping())
	if r.Added != 0 || r.Duplicates != 1 || len(w.db.rows) != 2 || len(w.src.fetched) != 0 {
		t.Errorf("the second run: %+v rows=%d fetched=%v", r, len(w.db.rows), w.src.fetched)
	}
}

func TestSkippingCopiesCanBeSwitchedOff(t *testing.T) {
	w := twins()
	r := w.mustRun(t, opts())
	if r.Added != 3 || r.Duplicates != 0 || w.pst("p1") == nil || w.db.heldCalls != 0 {
		t.Errorf("without the setting every item is indexed and nothing is asked: %+v asked=%d", r, w.db.heldCalls)
	}
}

func TestTheMailboxIsNeverLeftOutForACopy(t *testing.T) {
	w := twins()
	o := skipping()
	o.StoreFilter = "pst" // the data file was indexed before the mailbox
	w.mustRun(t, o)
	if w.pst("p1") == nil || w.row("e1") != nil {
		t.Fatal("setup: the data file alone")
	}
	o.StoreFilter = ""
	r := w.mustRun(t, o)
	if r.Added != 1 || r.Duplicates != 0 || w.row("e1") == nil || w.pst("p1") == nil {
		t.Errorf("the mailbox keeps its mail, whatever the data file holds: %+v", r)
	}
	if got := w.db.heldCalls; got != 1 {
		t.Errorf("the mailbox is not even asked about (the data file was, once): %d", got)
	}
}

func TestWhatTheIndexHoldsAlreadyIsNeverRemovedByASync(t *testing.T) {
	w := twins()
	w.mustRun(t, opts()) // both copies are in the index
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || r.Deleted != 0 || w.pst("p1") == nil || w.row("e1") == nil {
		t.Errorf("only maillens dedupe removes a copy: %+v", r)
	}
}

func TestACopyIsOnlyLeftOutForAMailThatIsReadCompletely(t *testing.T) {
	w := twins()
	delete(w.src.rcpts, "e1")                      // the mailbox message is stored without its recipients,
	w.src.rcptErr["e1"] = context.DeadlineExceeded // and the pass that reads them cannot
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || w.pst("p1") == nil {
		t.Errorf("the copy is indexed while its twin is incomplete: %+v", r)
	}
}

func TestNotTheSameMailIsNotACopy(t *testing.T) {
	for name, edit := range map[string]func(*model.Meta){
		"another subject":    func(m *model.Meta) { m.Subject = "Quarterly report (2)" },
		"another time":       func(m *model.Meta) { m.ReceivedAt = m.ReceivedAt.Add(time.Minute) },
		"another Message-ID": func(m *model.Meta) { m.InternetMessageID = "<other@x>" },
		"no Message-ID":      func(m *model.Meta) { m.InternetMessageID = "" },
		"no time":            func(m *model.Meta) { m.ReceivedAt = time.Time{} },
	} {
		w := twins()
		w.edit(`Old\Inbox`, "p1", edit)
		r := w.mustRun(t, skipping())
		if r.Duplicates != 0 || w.pst("p1") == nil {
			t.Errorf("%s: %+v", name, r)
		}
	}
	// the time counts to the second
	w := twins()
	w.edit(`Old\Inbox`, "p1", func(m *model.Meta) { m.ReceivedAt = m.ReceivedAt.Add(300 * time.Millisecond) })
	if r := w.mustRun(t, skipping()); r.Duplicates != 1 {
		t.Errorf("a fraction of a second is the same time: %+v", r)
	}
}

func TestACopyIsIndexedWhenTheMailIsGoneFromTheOtherStore(t *testing.T) {
	w := twins()
	w.mustRun(t, skipping())
	if w.pst("p1") != nil {
		t.Fatal("setup")
	}
	w.remove(`me\Inbox`, "e1") // deleted in the mailbox: the index follows, and the data file is all that is left of it
	r := w.mustRun(t, skipping())
	if r.Deleted != 1 || r.Added != 1 || r.Duplicates != 0 || w.row("e1") != nil || w.pst("p1") == nil {
		t.Errorf("the copy takes over: %+v", r)
	}
}

func TestAMovedItemIsNotAnAddedCopy(t *testing.T) {
	w := twins()
	w.mustRun(t, opts()) // everything is indexed, the copy included
	w.folderIn(pstKey, `Old\Archive`)
	w.remove(`Old\Inbox`, "p2")
	w.add(`Old\Archive`, "p2b", "<only@x>", 70, day(2), "only here") // moved: new entry id, same Message-ID and time
	w.edit(`Old\Archive`, "p2b", func(m *model.Meta) { m.Subject = "subject p2" })
	r := w.mustRun(t, skipping())
	if r.Moved != 1 || r.Duplicates != 0 || r.Added != 0 || w.pst("p2b") == nil || w.pst("p2") != nil {
		t.Errorf("the stored message follows the item: %+v", r)
	}
}

func TestAStoredMessageIsReadAgainWhenItsSizeChangesCopyOrNot(t *testing.T) {
	w := twins()
	w.mustRun(t, opts()) // the copy is in the index
	w.edit(`Old\Inbox`, "p1", func(m *model.Meta) { m.SizeBytes += 20000 })
	w.src.fetched = nil
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || r.Updated != 1 || strings.Join(w.src.fetched, ",") != "p1" {
		t.Errorf("what is stored is not a new item, so it is not left out: %+v fetched=%v", r, w.src.fetched)
	}
}

func TestCopiesDoNotUseUpTheLimit(t *testing.T) {
	w := twins()
	o := skipping()
	o.Limit = 2 // the mailbox mail and one more
	r := w.mustRun(t, o)
	if r.Added != 2 || r.Duplicates != 1 || w.pst("p2") == nil {
		t.Errorf("the copy costs nothing: %+v fetched=%v", r, w.src.fetched)
	}
}

func TestADryRunSaysHowManyCopiesItWouldLeaveOut(t *testing.T) {
	w := twins()
	o := skipping()
	o.StoreFilter = "mailbox" // the mailbox first
	w.mustRun(t, o)
	rows := len(w.db.rows)
	w.src.fetched = nil
	o.StoreFilter, o.DryRun = "pst", true
	r := w.mustRun(t, o)
	if r.Duplicates != 1 || r.Added != 0 || len(w.db.rows) != rows || len(w.src.fetched) != 0 {
		t.Errorf("the dry run counts the copy and changes nothing: %+v rows=%d fetched=%v", r, len(w.db.rows), w.src.fetched)
	}
}

func TestAFailedQuestionIndexesTheItems(t *testing.T) {
	w := twins()
	w.db.heldErr = context.DeadlineExceeded
	r := w.mustRun(t, skipping())
	if r.Duplicates != 0 || r.Added != 3 || w.pst("p1") == nil {
		t.Errorf("a copy in the index is a nuisance, a mail that is missing is a loss: %+v", r)
	}
}
