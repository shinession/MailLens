package engine

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
)

// A message that was read when the scan did not know its sender (the mail that the account sent itself has no sender address
// in Outlook's table, which the scan now fills in) gets the address without a read of the mail.

func TestTheSenderThatTheScanHasNowIsFilledInWithoutReadingTheMailAgain(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	if got := w.row("e3").m.SenderEmail; got != "" {
		t.Fatalf("the mail starts without a sender address: %q", got)
	}
	w.src.fetched = nil
	w.edit(`me\Sent`, "e3", func(m *model.Meta) { m.SenderEmail = "Me@Example.com" })

	r := w.mustRun(t, opts())
	if r.SendersFilled != 1 || w.db.senderUpdates != 1 {
		t.Errorf("one sender is filled in: %+v, asked for %d", r, w.db.senderUpdates)
	}
	if r.Added != 0 || r.Updated != 0 || r.Unchanged != 3 || len(w.src.fetched) != 0 {
		t.Errorf("the mail itself did not change and is not read again: %+v fetched=%v", r, w.src.fetched)
	}
	row := w.row("e3")
	if row.m.SenderEmail != "Me@Example.com" {
		t.Errorf("the sender address: %q", row.m.SenderEmail)
	}
	if !slices.Contains(row.people, "me@example.com") {
		t.Errorf("the sender is one of the people of the message (they may see it): %v", row.people)
	}
	for _, other := range []string{"e1", "e2"} {
		if w.row(other).m.SenderEmail != "" {
			t.Errorf("%s has no address in the scan and gets none", other)
		}
	}

	// the next run has nothing left to do
	r = w.mustRun(t, opts())
	if r.SendersFilled != 0 || w.db.senderUpdates != 1 {
		t.Errorf("a sender that is filled in is not filled in again: %+v, asked for %d", r, w.db.senderUpdates)
	}
}

func TestASenderThatIsKnownIsNeverReplacedByTheScan(t *testing.T) {
	w := standard()
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.SenderEmail = "first@example.com" })
	w.mustRun(t, opts())
	w.src.fetched = nil
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.SenderEmail = "second@example.com" })

	r := w.mustRun(t, opts())
	if r.SendersFilled != 0 || w.db.senderUpdates != 0 || w.row("e1").m.SenderEmail != "first@example.com" {
		t.Errorf("only a missing sender is filled in: %+v, asked for %d, now %q", r, w.db.senderUpdates, w.row("e1").m.SenderEmail)
	}
}

func TestNothingIsFilledInWhenTheScanHasNoSenderEither(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	r := w.mustRun(t, opts())
	if r.SendersFilled != 0 || w.db.senderUpdates != 0 {
		t.Errorf("nothing to fill in: %+v, asked for %d", r, w.db.senderUpdates)
	}
}

func TestAMailThatChangedAndLacksItsSenderIsUpdatedAndFilledIn(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.src.fetched = nil
	w.edit(`me\Sent`, "e3", func(m *model.Meta) { m.ModifiedAt = day(10); m.SenderEmail = "me@example.com" })

	r := w.mustRun(t, opts())
	if r.Updated != 1 || r.SendersFilled != 1 || len(w.src.fetched) != 0 {
		t.Errorf("the flags and the sender are both brought up to date without a read: %+v fetched=%v", r, w.src.fetched)
	}
	if row := w.row("e3"); row.m.SenderEmail != "me@example.com" || !row.m.ModifiedAt.Equal(day(10)) {
		t.Errorf("row: %+v", row.m)
	}
}

func TestAMailThatIsReadAgainKeepsTheSenderTheScanHasNow(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.src.fetched = nil
	w.edit(`me\Sent`, "e3", func(m *model.Meta) { m.SizeBytes = 350; m.SenderEmail = "me@example.com" })
	w.src.content["e3"] = model.Content{Body: "three, edited"}

	r := w.mustRun(t, opts())
	if strings.Join(w.src.fetched, ",") != "e3" || w.row("e3").m.SenderEmail != "me@example.com" {
		t.Errorf("a mail that is read again has its sender from the scan: %+v fetched=%v sender=%q", r, w.src.fetched, w.row("e3").m.SenderEmail)
	}
}

func TestADryRunFillsNothingIn(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.edit(`me\Sent`, "e3", func(m *model.Meta) { m.SenderEmail = "me@example.com" })
	o := opts()
	o.DryRun = true

	r := w.mustRun(t, o)
	if r.SendersFilled != 0 || w.db.senderUpdates != 0 || w.row("e3").m.SenderEmail != "" {
		t.Errorf("a dry run changes nothing: %+v, asked for %d", r, w.db.senderUpdates)
	}
}

func TestAFailureToFillTheSendersInStopsTheRunWithAnError(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.edit(`me\Sent`, "e3", func(m *model.Meta) { m.SenderEmail = "me@example.com" })
	w.db.senderErr = errors.New("the disk is full")

	_, err := w.run(opts())
	if err == nil || !strings.Contains(err.Error(), "fill in the senders") || !strings.Contains(err.Error(), "the disk is full") {
		t.Errorf("the failure is reported: %v", err)
	}
}

// A folder that was scanned for changes only does not list the items that did not change (the newest ones are listed again
// because of the overlap of the scan): the others are filled in by the next complete scan of the folder.
func TestAnUnchangedMailIsFilledInByTheNextCompleteScanOfItsFolder(t *testing.T) {
	w := standard().at(day(10))
	w.mustRun(t, incOpts())
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.SenderEmail = "me@example.com" }) // older than the watermark of the Inbox

	r := w.at(day(10).Add(time.Hour)).mustRun(t, incOpts())
	if r.ChangeFolders != 2 || r.SendersFilled != 0 || w.row("e1").m.SenderEmail != "" {
		t.Errorf("a scan for changes does not list an item that did not change: %+v sender=%q", r, w.row("e1").m.SenderEmail)
	}

	r = w.at(day(10).Add(25*time.Hour)).mustRun(t, incOpts()) // the last complete scan is old now
	if r.FullFolders != 2 || r.SendersFilled != 1 || w.row("e1").m.SenderEmail != "me@example.com" {
		t.Errorf("the complete scan fills it in: %+v sender=%q", r, w.row("e1").m.SenderEmail)
	}
}

func TestAStoredSenderSurvivesARereadWhoseScanHasNone(t *testing.T) {
	w := standard()
	w.edit(`me\Sent`, "e3", func(m *model.Meta) { m.SenderEmail = "me@example.com" })
	w.mustRun(t, opts())
	if got := w.row("e3").m.SenderEmail; got != "me@example.com" {
		t.Fatalf("the mail starts with its sender: %q", got)
	}
	w.src.fetched = nil
	// Outlook did not say which address the account has this time, and the mail has to be read again
	w.edit(`me\Sent`, "e3", func(m *model.Meta) { m.SenderEmail = ""; m.SizeBytes = 350 })
	w.src.content["e3"] = model.Content{Body: "three, edited"}

	w.mustRun(t, opts())
	row := w.row("e3")
	if strings.Join(w.src.fetched, ",") != "e3" || row.m.Body != "three, edited" {
		t.Fatalf("the mail was read again: fetched=%v body=%q", w.src.fetched, row.m.Body)
	}
	if row.m.SenderEmail != "me@example.com" || !slices.Contains(row.people, "me@example.com") {
		t.Errorf("the sender is kept, with the people of the message: %q %v", row.m.SenderEmail, row.people)
	}
}
