package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

func incOpts() Options {
	o := opts()
	o.Incremental, o.WatermarkOverlap, o.FullScanEvery, o.CheckCounts = true, 30*time.Minute, 24*time.Hour, true
	return o
}

// at sets the time of the next run.
func (w *world) at(t time.Time) *world { w.clock = t; return w }

// scanned returns how the folders were scanned since the last call: complete scans and scans for changes.
func (w *world) scanned() (full, changes int) {
	for _, s := range w.src.scans {
		if s.since.IsZero() {
			full++
		} else {
			changes++
		}
	}
	w.src.scans = nil
	return
}

func (w *world) state(folder string) model.ScanState { return w.db.states[rowKey(mailbox, folder)] }

func TestTheFirstRunScansCompletelyAndTheNextOnesLookForChangesOnly(t *testing.T) {
	w := standard().at(day(10))
	r := w.mustRun(t, incOpts())
	if full, ch := w.scanned(); full != 2 || ch != 0 || r.FullFolders != 2 || r.Added != 3 {
		t.Errorf("the first run has no watermark and scans everything: full=%d changes=%d %+v", full, ch, r)
	}
	if s := w.state(`me\Inbox`); !s.Watermark.Equal(day(2)) || s.ItemCount != 2 || s.IndexedCount != 2 || !s.LastFullAt.Equal(day(10)) {
		t.Errorf("the state of the Inbox: %+v", s)
	}

	w.src.fetched = nil
	r = w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	full, ch := w.scanned()
	if full != 0 || ch != 2 || r.FullFolders != 0 || r.ChangeFolders != 2 {
		t.Errorf("nothing changed: both folders are only scanned for changes: full=%d changes=%d %+v", full, ch, r)
	}
	if r.Added+r.Updated+r.Moved+r.Deleted != 0 || r.Unchanged != 3 || len(w.src.fetched) != 0 {
		t.Errorf("an unchanged mailbox changes nothing and reads nothing, and every message counts as unchanged: %+v fetched=%v", r, w.src.fetched)
	}
}

func TestANewMailIsFoundWithoutScanningTheFolderCompletely(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()
	w.src.fetched = nil

	w.add(`me\Inbox`, "e4", "<4>", 400, day(10), "four")
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if full, _ := w.scanned(); full != 0 || r.Added != 1 || strings.Join(w.src.fetched, ",") != "e4" || r.Unchanged != 3 {
		t.Errorf("a new mail is found by the scan for changes: full=%d %+v fetched=%v", full, r, w.src.fetched)
	}
	if s := w.state(`me\Inbox`); !s.Watermark.Equal(day(10)) || s.ItemCount != 3 || s.IndexedCount != 3 {
		t.Errorf("the state moved on: %+v", s)
	}
}

func TestADeletedMailIsFoundBecauseTheItemCountChanged(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()

	w.remove(`me\Inbox`, "e1")
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if r.Deleted != 1 || w.row("e1") != nil || len(w.db.rows) != 2 {
		t.Errorf("the deletion is mirrored in the next run, not a day later: %+v", r)
	}
	if r.FullFolders != 1 || r.ChangeFolders != 1 {
		t.Errorf("only the folder whose count changed is scanned completely: %+v", r)
	}
	if w.state(`me\Inbox`).ItemCount != 1 || w.state(`me\Inbox`).IndexedCount != 1 {
		t.Errorf("the state follows: %+v", w.state(`me\Inbox`))
	}
}

func TestAMoveBetweenFoldersIsFoundThroughTheCountsOfBothFolders(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.src.fetched = nil
	idBefore := w.row("e2").id

	// A moved item keeps its modification time, so the scan for changes cannot see it in the new folder.
	w.remove(`me\Inbox`, "e2")
	w.add(`me\Sent`, "e2-moved", "<2>", 200, day(2), "two")
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if r.Moved != 1 || r.Deleted != 0 || r.Added != 0 || len(w.src.fetched) != 0 {
		t.Errorf("a move is followed, not read again: %+v fetched=%v", r, w.src.fetched)
	}
	if w.row("e2-moved") == nil || w.row("e2-moved").id != idBefore || w.row("e2-moved").m.FolderPath != `me\Sent` {
		t.Error("the stored message follows the item")
	}
}

func TestAMailThatArrivesLateWithAnOldModificationTimeIsFoundThroughTheCount(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())

	// Outlook downloaded it after a long time offline: it was modified long before the watermark.
	w.add(`me\Inbox`, "e5", "<5>", 500, day(1), "five")
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if r.Added != 1 || w.row("e5") == nil || r.FullFolders != 1 {
		t.Errorf("the count says one item more than the scan for changes found: %+v", r)
	}
}

func TestReadingAMailIsAnUpdateWithoutAFullScanOrARead(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()
	w.src.fetched = nil

	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.ModifiedAt = day(10); m.Importance = 2 })
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if full, _ := w.scanned(); full != 0 || r.Updated != 1 || len(w.src.fetched) != 0 || w.row("e1").m.Importance != 2 {
		t.Errorf("full=%d %+v fetched=%v", full, r, w.src.fetched)
	}
}

func TestAFolderIsScannedCompletelyWhenItsLastCompleteScanIsOld(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()

	w.at(day(10).Add(23*time.Hour)).mustRun(t, incOpts())
	if full, ch := w.scanned(); full != 0 || ch != 2 {
		t.Errorf("after 23 hours the scans are for changes: full=%d changes=%d", full, ch)
	}
	r := w.at(day(10).Add(25*time.Hour)).mustRun(t, incOpts())
	if full, ch := w.scanned(); full != 2 || ch != 0 || r.FullFolders != 2 {
		t.Errorf("after 25 hours (full_scan_hours is 24) everything is scanned completely: full=%d changes=%d", full, ch)
	}
	if !w.state(`me\Inbox`).LastFullAt.Equal(day(10).Add(25 * time.Hour)) {
		t.Errorf("the time of the complete scan moves on: %v", w.state(`me\Inbox`).LastFullAt)
	}
}

func TestACompleteScanCanBeAskedForAndTheOverlapIsApplied(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()

	o := incOpts()
	o.Full = true
	w.at(day(10).Add(time.Hour)).mustRun(t, o)
	if full, ch := w.scanned(); full != 2 || ch != 0 {
		t.Errorf("-full scans everything: full=%d changes=%d", full, ch)
	}

	w.at(day(10).Add(2*time.Hour)).mustRun(t, incOpts())
	for _, s := range w.src.scans {
		want := map[string]time.Time{`me\Inbox`: day(2).Add(-30*time.Minute - timeSlack), `me\Sent`: day(3).Add(-30*time.Minute - timeSlack)}[s.folder]
		if !s.since.Equal(want) {
			t.Errorf("%s: the scan starts 30 minutes (and the slack) before the watermark: %v, want %v", s.folder, s.since, want)
		}
	}
}

func TestNothingIsRememberedWhenTheRunDidNotSeeOrApplyEverything(t *testing.T) {
	t.Run("a limit leaves messages unread", func(t *testing.T) {
		w := standard().at(day(10))
		o := incOpts()
		o.Limit = 2
		w.mustRun(t, o)
		if w.db.saves != 0 || len(w.db.states) != 0 {
			t.Errorf("a watermark past an unread message would hide it: %v", w.db.states)
		}
		r := w.mustRun(t, incOpts())
		if r.Added != 1 || w.row("e1") == nil || w.db.saves == 0 {
			t.Errorf("the next run reads the rest and remembers: %+v", r)
		}
	})

	t.Run("a run that is interrupted", func(t *testing.T) {
		w := standard().at(day(10))
		ctx, cancel := context.WithCancel(context.Background())
		w.src.cancel, w.src.cancelAfter = cancel, 1
		e := &Engine{Src: w.src, DB: w.db, Opt: incOpts(), Now: func() time.Time { return w.clock }}
		if _, err := e.Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
		if w.db.saves != 0 {
			t.Error("an interrupted run remembers nothing")
		}
	})

	t.Run("a folder that cannot be scanned", func(t *testing.T) {
		w := standard().at(day(10))
		w.src.scanErr[`me\Sent`] = errors.New("damaged")
		w.mustRun(t, incOpts())
		if w.db.saves != 0 {
			t.Error("an incomplete scan remembers nothing")
		}
	})

	t.Run("deletions held back by a safeguard", func(t *testing.T) {
		w := newWorld().at(day(30))
		w.folder(`me\Inbox`)
		for i := 0; i < 20; i++ {
			w.add(`me\Inbox`, fmt.Sprintf("e%02d", i), fmt.Sprintf("<%d>", i), int64(100+i), day(1).Add(time.Duration(i)*time.Minute), "text")
		}
		w.mustRun(t, incOpts())
		saves := w.db.saves
		for i := 0; i < 15; i++ {
			w.remove(`me\Inbox`, fmt.Sprintf("e%02d", i))
		}
		r := w.at(day(30).Add(time.Hour)).mustRun(t, incOpts())
		if r.DeletionsBlocked != 15 || w.db.saves != saves {
			t.Errorf("a refused mass deletion must be looked at again by the next run: %+v saves %d -> %d", r, saves, w.db.saves)
		}
		o := incOpts()
		o.AllowMassDelete = true
		if r := w.at(day(30).Add(2*time.Hour)).mustRun(t, o); r.Deleted != 15 {
			t.Errorf("-allow-mass-delete scans completely and deletes: %+v", r)
		}
	})

	t.Run("mirroring switched off is no reason to forget", func(t *testing.T) {
		w := standard().at(day(10))
		o := incOpts()
		o.MirrorDeletions = false
		w.mustRun(t, o)
		w.remove(`me\Inbox`, "e1")
		w.at(day(10).Add(time.Hour)).mustRun(t, o)
		w.scanned()
		saves := w.db.saves
		w.at(day(10).Add(2*time.Hour)).mustRun(t, o)
		if w.db.saves == saves {
			t.Error("an archive that keeps deleted mail still remembers its scans")
		}
	})
}

func TestTheIndexChangedBehindTheBackIsRepairedByACompleteScan(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()

	delete(w.db.rows, rowKey(mailbox, "e1")) // someone emptied part of the table
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if r.Added != 1 || w.row("e1") == nil || r.FullFolders != 1 {
		t.Errorf("the folder whose stored messages differ from what the last run left is scanned completely: %+v", r)
	}
}

func TestASourceThatCannotFilterFallsBackToACompleteScan(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()
	w.src.noFilter = true
	w.add(`me\Inbox`, "e4", "<4>", 400, day(10), "four")
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if r.Added != 1 || r.FullFolders != 2 || r.ChangeFolders != 0 {
		t.Errorf("%+v", r)
	}
}

func TestWithoutCountsOnlyTheDailyCompleteScanSeesADeletion(t *testing.T) {
	w := standard().at(day(10))
	o := incOpts()
	o.CheckCounts = false
	w.mustRun(t, o)
	w.remove(`me\Inbox`, "e1")
	if r := w.at(day(10).Add(time.Hour)).mustRun(t, o); r.Deleted != 0 || w.row("e1") == nil {
		t.Errorf("a scan for changes cannot see a deletion: %+v", r)
	}
	if r := w.at(day(10).Add(25*time.Hour)).mustRun(t, o); r.Deleted != 1 || w.row("e1") != nil {
		t.Errorf("the complete scan finds it: %+v", r)
	}

	// states written without counts are not trusted once counting is switched on
	w2 := standard().at(day(10))
	w2.mustRun(t, o)
	w2.scanned()
	w2.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if full, _ := w2.scanned(); full != 2 {
		t.Errorf("no earlier count: a complete scan first, got %d", full)
	}
}

func TestACountThatIsNotAvailableDoesNotStopTheRun(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()
	w.src.countErr = errors.New("no count")
	w.add(`me\Inbox`, "e4", "<4>", 400, day(10), "four")
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if full, _ := w.scanned(); r.Added != 1 || full != 0 {
		t.Errorf("an unknown count means a scan for changes without the cross-check: full=%d %+v", full, r)
	}
}

func TestTheWatermarkNeverPassesTheTimeOfTheScan(t *testing.T) {
	w := standard().at(day(10))
	w.add(`me\Inbox`, "e9", "<9>", 900, day(1), "from the future")
	w.edit(`me\Inbox`, "e9", func(m *model.Meta) { m.ModifiedAt = time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC) })
	w.mustRun(t, incOpts())
	if got := w.state(`me\Inbox`).Watermark; !got.Equal(day(10)) {
		t.Errorf("a wrong clock must not hide every later change: %v", got)
	}
}

func TestAnEmptyFolderGetsAWatermarkToo(t *testing.T) {
	w := standard().at(day(10))
	w.folder(`me\Empty`)
	w.mustRun(t, incOpts())
	if got := w.state(`me\Empty`).Watermark; !got.Equal(day(10)) {
		t.Errorf("%v", got)
	}
	w.scanned()
	w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if full, _ := w.scanned(); full != 0 {
		t.Errorf("an empty folder is not scanned completely again and again: %d", full)
	}
}

func TestTheStateOfAFolderThatIsGoneIsForgotten(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.src.folders[mailbox] = w.src.folders[mailbox][:1] // `me\Sent` is gone
	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if r.Deleted != 1 {
		t.Errorf("the messages of a folder that is gone are removed like any other: %+v", r)
	}
	if _, ok := w.db.states[rowKey(mailbox, `me\Sent`)]; ok {
		t.Error("its state is forgotten")
	}
}

func TestRetryFailedNeedsEveryItem(t *testing.T) {
	w := standard().at(day(10))
	w.src.fetchErr["e2"] = errors.New("corrupt")
	w.mustRun(t, incOpts())
	delete(w.src.fetchErr, "e2")
	o := incOpts()
	o.RetryFailed = true
	r := w.at(day(10).Add(time.Hour)).mustRun(t, o)
	if r.Updated != 1 || w.row("e2").m.Body != "two" {
		t.Errorf("an item that did not change is not in a scan for changes: %+v", r)
	}
}

func TestAFolderFilterKeepsTheStatesOfTheOtherFolders(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	o := incOpts()
	o.FolderFilter = "sent"
	w.at(day(10).Add(time.Hour)).mustRun(t, o)
	if _, ok := w.db.states[rowKey(mailbox, `me\Inbox`)]; !ok {
		t.Error("a partial run must not forget the folders it did not look at")
	}
}

// ---- one schema, one mailbox ----

func TestASchemaOfAnotherMailboxIsRefusedAndNothingIsWritten(t *testing.T) {
	w := standard()
	w.db.mailbox = "mailbox:someone-else"
	_, err := w.run(opts())
	var mm *store.MailboxMismatch
	if !errors.Is(err, store.ErrMailboxMismatch) || !errors.As(err, &mm) || mm.Bound != "mailbox:someone-else" || mm.Got != mailbox {
		t.Fatalf("got %v", err)
	}
	if len(w.db.rows) != 0 || len(w.db.runs) != 0 || len(w.src.fetched) != 0 || len(w.src.scans) != 0 {
		t.Error("nothing is read or written for another mailbox")
	}
}

func TestTheFirstRunBindsTheSchemaToTheMailbox(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	if w.db.mailbox != mailbox {
		t.Errorf("bound to %q", w.db.mailbox)
	}

	other := standard()
	o := opts()
	o.DryRun = true
	other.mustRun(t, o)
	if other.db.mailbox != "" {
		t.Error("a dry run changes nothing, not even the binding")
	}
}

func TestASchemaWithTheMessagesOfAnotherMailboxBelongsToThatMailbox(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.db.mailbox = "" // a schema from before the binding existed
	w.src.stores[0] = source.Store{Key: "mailbox:you", Kind: "mailbox", DisplayName: "you"}
	if _, err := w.run(opts()); !errors.Is(err, store.ErrMailboxMismatch) {
		t.Errorf("the stored messages say whose schema it is: %v", err)
	}
}

func TestAStoreFilterDoesNotGetPastTheMailboxCheck(t *testing.T) {
	w := standard()
	w.src.stores = append(w.src.stores, source.Store{Key: `pst:d:\mail\old.pst`, Kind: "pst", DisplayName: "Old"})
	w.folderIn(`pst:d:\mail\old.pst`, `Old\Inbox`)
	w.add(`Old\Inbox`, "p1", "<p1>", 50, day(1), "old mail")
	w.db.mailbox = "mailbox:someone-else"
	o := opts()
	o.StoreFilter = "pst"
	if _, err := w.run(o); !errors.Is(err, store.ErrMailboxMismatch) {
		t.Errorf("the data files of another profile must not slip in through a filter: %v", err)
	}
	if len(w.db.rows) != 0 {
		t.Error("nothing was written")
	}
}

// A version that reads kinds of items the one before it left out: they were there all the time, so neither their modification
// time nor the number of items of the folder gives them away.
func TestAVersionWithAnotherRuleAboutTheItemsScansEverythingOnce(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.scanned()
	for k, s := range w.db.states { // as the version before it left them
		if s.ItemRule != ItemRule {
			t.Fatalf("%s: the rule of the scan is not remembered: %+v", k, s)
		}
		s.ItemRule, s.ItemCount = 0, s.ItemCount+1 // it counted the meeting request and did not index it
		w.db.states[k] = s
	}
	w.add(`me\Inbox`, "meeting", "<m>", 300, day(1), "a meeting request from long ago")
	w.add(`me\Sent`, "answer", "<a>", 300, day(1), "an answer from long ago")

	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if full, ch := w.scanned(); full != 2 || ch != 0 || r.Added != 2 || w.row("meeting") == nil || w.row("answer") == nil {
		t.Fatalf("the first run of the new version: full=%d changes=%d %+v", full, ch, r)
	}
	r = w.at(day(10).Add(2*time.Hour)).mustRun(t, incOpts())
	if full, ch := w.scanned(); full != 0 || ch != 2 || r.Added+r.Deleted+r.Updated != 0 {
		t.Errorf("once is enough: full=%d changes=%d %+v", full, ch, r)
	}
}

// The scan for changes of a folder does not claim a rule that its last complete scan did not follow.
func TestOnlyACompleteScanTakesOverTheRule(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	e := &Engine{Src: w.src, DB: w.db, Opt: incOpts(), Now: func() time.Time { return day(10).Add(time.Hour) }}
	fs := []*folderScan{{folder: source.Folder{StoreKey: mailbox, Path: `me\Inbox`}, prior: model.ScanState{FolderPath: `me\Inbox`, Watermark: day(2), ItemRule: 7}, ok: true, count: 2}}
	e.saveStates(context.Background(), source.Store{Key: mailbox, Kind: "mailbox"}, fs, nil, nil, day(10), e.log())
	if got := w.state(`me\Inbox`).ItemRule; got != 7 {
		t.Errorf("after a scan for changes: %d", got)
	}
	fs[0].full = true
	e.saveStates(context.Background(), source.Store{Key: mailbox, Kind: "mailbox"}, fs, nil, nil, day(10), e.log())
	if got := w.state(`me\Inbox`).ItemRule; got != ItemRule {
		t.Errorf("after a complete scan: %d", got)
	}
}
