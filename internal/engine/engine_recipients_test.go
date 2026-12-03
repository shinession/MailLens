package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
	"maillens/internal/source"
)

// All the mail here is invented: the people are example addresses.

func rcpt(kind int, name, addr string) model.Recipient {
	return model.Recipient{Kind: kind, Name: name, Address: addr}
}

// setRecipients gives an item its sender and its recipients, as Outlook reports them.
func (w *world) setRecipients(folder, entry, sender string, rs ...model.Recipient) {
	w.edit(folder, entry, func(m *model.Meta) { m.SenderEmail = sender })
	var names []string
	for _, r := range rs {
		if r.Kind == model.RcptBcc {
			names = append(names, r.Name)
		}
	}
	w.src.rcpts[entry] = model.Recipients{List: rs, BccNames: strings.Join(names, "; ")}
}

// people is who a stored message is about, in a fixed order.
func (w *world) people(entry string) string {
	p := slices.Clone(w.row(entry).people)
	slices.Sort(p)
	return strings.Join(p, ",")
}

// mailWithRecipients adds a mail of a day, sent by sender@ to one person.
func (w *world) mailWithRecipients(folder, entry string, d int, sender, to string) {
	w.add(folder, entry, "<"+entry+">", int64(100+d), day(d), "text of "+entry)
	w.setRecipients(folder, entry, sender, rcpt(model.RcptTo, to, to))
}

// pendingWorld is an index whose messages are stored without their recipients: the recipients pass could not read them
// the first time. n mails of the days 1..n, the mail of day d is from "s<d>@example.com" to "r<d>@example.com".
func pendingWorld(t *testing.T, n int) *world {
	t.Helper()
	w := newWorld()
	w.folder(`me\Inbox`)
	for d := 1; d <= n; d++ {
		w.mailWithRecipients(`me\Inbox`, fmt.Sprintf("m%d", d), d, fmt.Sprintf("s%d@example.com", d), fmt.Sprintf("r%d@example.com", d))
		w.src.rcptErr[fmt.Sprintf("m%d", d)] = errors.New("the item cannot be opened")
	}
	// the first run stores the mail with the text but without the recipients: Outlook hands them over only through the pass
	for d := 1; d <= n; d++ {
		w.src.content[fmt.Sprintf("m%d", d)] = model.Content{Body: fmt.Sprintf("text of m%d", d)}
	}
	saved := w.src.rcpts
	w.src.rcpts = map[string]model.Recipients{} // Fetch hands none over, the pass fails
	w.mustRun(t, opts())
	w.src.rcpts = saved
	for d := 1; d <= n; d++ {
		if r := w.row(fmt.Sprintf("m%d", d)); r == nil || r.rcptDone {
			t.Fatalf("the setup must leave m%d with its recipients not read", d)
		}
	}
	w.src.rcptErr, w.src.rcptCalls, w.src.order, w.src.fetched = map[string]error{}, nil, nil, nil
	return w
}

func TestTheRecipientsOfANewMailComeWithTheMail(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.add(`me\Inbox`, "m1", "<1>", 100, day(1), "text")
	w.setRecipients(`me\Inbox`, "m1", "Jane@Example.com",
		rcpt(model.RcptTo, "Una", "una@example.com"), rcpt(model.RcptCc, "Ben", "ben@example.com"), rcpt(model.RcptBcc, "Cleo", "cleo@example.com"))
	r := w.mustRun(t, opts())

	if got := w.people("m1"); got != "ben@example.com,cleo@example.com,jane@example.com,una@example.com" {
		t.Errorf("the message is about the sender and everybody on the lists: %s", got)
	}
	if row := w.row("m1"); !row.rcptDone || strings.Join(row.bccAddrs, ",") != "cleo@example.com" || row.bccNames != "Cleo" {
		t.Errorf("done=%v bcc=%v names=%q", row.rcptDone, row.bccAddrs, row.bccNames)
	}
	if len(w.src.rcptCalls) != 0 || r.Recipients.Messages != 0 {
		t.Errorf("a mail that was read with its recipients needs no pass: calls=%v %+v", w.src.rcptCalls, r.Recipients)
	}
}

func TestAMessageWhoseRecipientsWereNotReadBelongsToItsSenderUntilThePassReadsThem(t *testing.T) {
	w := pendingWorld(t, 3)
	for d := 1; d <= 3; d++ {
		if got, want := w.people(fmt.Sprintf("m%d", d)), fmt.Sprintf("s%d@example.com", d); got != want {
			t.Errorf("m%d is about its sender only: %s", d, got)
		}
	}
	r := w.mustRun(t, opts())

	if got := strings.Join(w.src.rcptCalls, ","); got != "m3,m2,m1" {
		t.Errorf("the pass goes newest first: %s", got)
	}
	if r.Recipients.Messages != 3 || r.Recipients.Failed != 0 || r.Recipients.Remaining != 0 || w.db.rcptSaves != 3 {
		t.Errorf("%+v saves=%d", r.Recipients, w.db.rcptSaves)
	}
	for d := 1; d <= 3; d++ {
		entry := fmt.Sprintf("m%d", d)
		if got, want := w.people(entry), fmt.Sprintf("r%d@example.com,s%d@example.com", d, d); got != want || !w.row(entry).rcptDone {
			t.Errorf("%s: people %s (want %s) done=%v", entry, got, want, w.row(entry).rcptDone)
		}
	}
	if r.Added != 0 || len(w.src.fetched) != 0 {
		t.Errorf("the pass reads recipients, not the mail again: %+v fetched=%v", r, w.src.fetched)
	}

	w.src.rcptCalls = nil
	if r := w.mustRun(t, opts()); len(w.src.rcptCalls) != 0 || r.Recipients.Messages != 0 {
		t.Errorf("a message that is done is not read again: %v %+v", w.src.rcptCalls, r.Recipients)
	}
}

func TestMessagesThatCannotBeReadStayPendingAndAreTriedAgain(t *testing.T) {
	w := pendingWorld(t, 4)
	w.src.rcptErr["m4"] = errors.New("the item cannot be opened")
	w.src.rcptErr["m2"] = errors.New("the item cannot be opened")
	r := w.mustRun(t, opts())
	if r.Recipients.Messages != 2 || r.Recipients.Failed != 2 {
		t.Errorf("%+v", r.Recipients)
	}
	if w.row("m4").rcptDone || w.row("m2").rcptDone || !w.row("m3").rcptDone || !w.row("m1").rcptDone {
		t.Errorf("only the two that could be read are done")
	}
	if got := w.people("m4"); got != "s4@example.com" {
		t.Errorf("a pending message stays visible to its sender, and to nobody else: %s", got)
	}

	w.src.rcptErr, w.src.rcptCalls = map[string]error{}, nil
	r = w.mustRun(t, opts())
	if got := strings.Join(w.src.rcptCalls, ","); got != "m4,m2" || r.Recipients.Messages != 2 || !w.row("m4").rcptDone || !w.row("m2").rcptDone {
		t.Errorf("the next run reads the two that are left: %s %+v", got, r.Recipients)
	}
}

func TestTheRecipientsPassGivesUpWhenTooManyMessagesInARowFail(t *testing.T) {
	w := pendingWorld(t, 15)
	for d := 1; d <= 15; d++ {
		w.src.rcptErr[fmt.Sprintf("m%d", d)] = errors.New("Outlook does not answer")
	}
	r := w.mustRun(t, opts())
	if r.Recipients.Failed != recipientFailuresInARow || r.Recipients.Messages != 0 || r.Recipients.Abandoned != 15-recipientFailuresInARow ||
		r.Recipients.Remaining != 0 || len(w.src.rcptCalls) != recipientFailuresInARow {
		t.Errorf("it stops after %d failures instead of trying every message and filling the log: %+v calls=%d", recipientFailuresInARow, r.Recipients, len(w.src.rcptCalls))
	}

	// a message that works in between starts the count again
	w2 := pendingWorld(t, 30)
	for d := 1; d <= 30; d += 2 {
		w2.src.rcptErr[fmt.Sprintf("m%d", d)] = errors.New("this one cannot be opened")
	}
	r = w2.mustRun(t, opts())
	if r.Recipients.Failed != 15 || r.Recipients.Messages != 15 || r.Recipients.Remaining != 0 {
		t.Errorf("failures that are not in a row do not stop the pass: %+v", r.Recipients)
	}

	// and the rest follows once Outlook answers
	w.src.rcptErr, w.src.rcptCalls = map[string]error{}, nil
	r = w.mustRun(t, opts())
	if r.Recipients.Messages != 15 || r.Recipients.Remaining != 0 {
		t.Errorf("%+v", r.Recipients)
	}
}

// Messages that can never be read must not stand in the way of the older ones: they are the newest, so they come first in
// every run, and ten in a row end a run.
func TestMessagesThatFailForGoodDoNotBlockTheOlderOnes(t *testing.T) {
	w := pendingWorld(t, 30)
	for d := 21; d <= 30; d++ { // the newest ten
		w.src.rcptErr[fmt.Sprintf("m%d", d)] = errors.New("this item cannot be opened")
	}
	// without a memory every run stops at the same ten, and the twenty behind them are never reached
	for i := 1; i <= 2; i++ {
		r := w.mustRun(t, opts())
		if r.Recipients.Messages != 0 || r.Recipients.Failed != recipientFailuresInARow || r.Recipients.Abandoned != 20 || r.Recipients.Waiting != 0 {
			t.Fatalf("run %d without a memory: %+v", i, r.Recipients)
		}
	}

	o := opts()
	o.RecipientRetry = NewRetryMemory() // what the background sync keeps for the life of the process
	r := w.mustRun(t, o)                // run 1: stops at the ten, which are remembered
	if r.Recipients.Failed != 10 || r.Recipients.Abandoned != 20 || r.Recipients.Messages != 0 {
		t.Fatalf("run 1: %+v", r.Recipients)
	}
	w.src.rcptCalls = nil
	r = w.mustRun(t, o) // run 2: the ten wait, the twenty behind them are read
	if r.Recipients.Messages != 20 || r.Recipients.Waiting != 10 || r.Recipients.Failed != 0 || r.Recipients.Abandoned != 0 {
		t.Fatalf("run 2: %+v", r.Recipients)
	}
	var want []string
	for d := 20; d >= 1; d-- {
		want = append(want, fmt.Sprintf("m%d", d))
	}
	if got := strings.Join(w.src.rcptCalls, ","); got != strings.Join(want, ",") {
		t.Errorf("run 2 read %s", got)
	}
	for d := 1; d <= 20; d++ {
		if !w.row(fmt.Sprintf("m%d", d)).rcptDone {
			t.Errorf("m%d should be done", d)
		}
	}
	for i := 3; i <= 4; i++ { // runs 3 and 4: nothing is asked, the ten still wait
		w.src.rcptCalls = nil
		r = w.mustRun(t, o)
		if len(w.src.rcptCalls) != 0 || r.Recipients.Waiting != 10 {
			t.Errorf("run %d: %v %+v", i, w.src.rcptCalls, r.Recipients)
		}
	}
	// run 5: their turn has come again, and Outlook can read them now
	w.src.rcptErr, w.src.rcptCalls = map[string]error{}, nil
	r = w.mustRun(t, o)
	if r.Recipients.Messages != 10 || r.Recipients.Waiting != 0 || len(w.src.rcptCalls) != 10 {
		t.Errorf("run 5: %+v %v", r.Recipients, w.src.rcptCalls)
	}
	for d := 21; d <= 30; d++ {
		if !w.row(fmt.Sprintf("m%d", d)).rcptDone {
			t.Errorf("m%d should be done in the end", d)
		}
	}
}

func TestTheRetryMemory(t *testing.T) {
	var none *RetryMemory // a program without a memory: every method is a no-op
	none.nextRun()
	none.failed(1)
	none.forget(1)
	if none.waiting(1) {
		t.Error("nothing is remembered without a memory")
	}

	m := NewRetryMemory()
	m.nextRun() // run 1
	m.failed(7)
	if !m.waiting(7) || m.waiting(8) {
		t.Error("a message that failed waits, another one does not")
	}
	for i := 0; i < recipientSkipRuns; i++ { // runs 2, 3 and 4
		m.nextRun()
		if !m.waiting(7) {
			t.Errorf("it waits in run %d", i+2)
		}
	}
	m.nextRun() // run 5
	if m.waiting(7) {
		t.Error("its turn has come in run 5")
	}
	m.failed(7)
	m.forget(7)
	if m.waiting(7) {
		t.Error("a message that was read after all is forgotten")
	}
	// the memory is bounded: what does not fit is tried again at the next run, which is the safe side
	for id := int64(1000); id < 1000+retryMemoryMax; id++ {
		m.failed(id)
	}
	m.failed(1)
	if m.waiting(1) {
		t.Error("a full memory does not take more")
	}
	if !m.waiting(1000) {
		t.Error("what it holds, it keeps")
	}
}

func TestAMessageThatVanishedBeforeItsRecipientsWereReadIsCounted(t *testing.T) {
	w := pendingWorld(t, 3)
	w.src.rcptErr["m2"] = fmt.Errorf("%w: gone", source.ErrGone)
	r := w.mustRun(t, opts())
	if r.Recipients.Gone != 1 || r.Recipients.Messages != 2 || r.Recipients.Failed != 0 {
		t.Errorf("%+v", r.Recipients)
	}
	if w.row("m2").rcptDone {
		t.Error("the message is left alone: the next scan removes it")
	}
}

func TestATimeSliceLeavesTheRestOfTheRecipientsForTheNextRun(t *testing.T) {
	w := pendingWorld(t, 6)
	o := opts()
	o.RecipientSlice = 150 * time.Second
	// a clock that moves a minute every time it is read: the slice is used up after two messages
	tick := day(20)
	e := &Engine{Src: w.src, DB: w.db, Opt: o, Now: func() time.Time { tick = tick.Add(time.Minute); return tick }}
	r, err := e.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Recipients.Messages != 2 || r.Recipients.Remaining != 4 || strings.Join(w.src.rcptCalls, ",") != "m6,m5" {
		t.Errorf("the newest two, and four are left for the next run: %+v calls=%v", r.Recipients, w.src.rcptCalls)
	}

	w.src.rcptCalls = nil
	r = w.mustRun(t, opts()) // no slice, as in "maillens sync"
	if r.Recipients.Messages != 4 || r.Recipients.Remaining != 0 || strings.Join(w.src.rcptCalls, ",") != "m4,m3,m2,m1" {
		t.Errorf("the next run does the rest: %+v calls=%v", r.Recipients, w.src.rcptCalls)
	}
}

func TestALimitAlsoLimitsTheRecipientsOfARun(t *testing.T) {
	w := pendingWorld(t, 3)
	o := opts()
	o.Limit = 2
	w.mustRun(t, o)
	if got := strings.Join(w.src.rcptCalls, ","); got != "m3,m2" {
		t.Errorf("the recipients of the two newest messages: %s", got)
	}
	w.src.rcptCalls = nil
	w.mustRun(t, opts())
	if got := strings.Join(w.src.rcptCalls, ","); got != "m1" {
		t.Errorf("the next run does the rest: %s", got)
	}
}

func TestADryRunReadsNoRecipients(t *testing.T) {
	w := pendingWorld(t, 2)
	o := opts()
	o.DryRun = true
	w.mustRun(t, o)
	if len(w.src.rcptCalls) != 0 || w.db.rcptSaves != 0 || w.row("m1").rcptDone {
		t.Error("a dry run changes nothing")
	}
}

func TestAnInterruptedRecipientsPassKeepsWhatWasRead(t *testing.T) {
	w := pendingWorld(t, 5)
	ctx, cancel := context.WithCancel(context.Background())
	w.src.cancel, w.src.cancelAfterRcpt = cancel, 3
	e := &Engine{Src: w.src, DB: w.db, Opt: opts()}
	_, err := e.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("an interrupted run reports it: %v", err)
	}
	done := 0
	for d := 1; d <= 5; d++ {
		if w.row(fmt.Sprintf("m%d", d)).rcptDone {
			done++
		}
	}
	if done != 2 || !w.row("m5").rcptDone || !w.row("m4").rcptDone {
		t.Errorf("the two messages read before the interruption are kept, the rest waits: %d", done)
	}

	w.src.cancelAfterRcpt, w.src.rcptCalls = 0, nil
	w.mustRun(t, opts())
	if got := strings.Join(w.src.rcptCalls, ","); got != "m3,m2,m1" || !w.row("m1").rcptDone {
		t.Errorf("resumed: %s", got)
	}
}

func TestTheRecipientsAreReadBeforeTheAttachmentsAreSaved(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	w.addMail(`me\Inbox`, "m2", 2, file("b.txt", "b"))
	w.src.rcptErr["m1"], w.src.rcptErr["m2"] = errors.New("not now"), errors.New("not now")
	w.mustRun(t, opts())

	first, seen := -1, 0
	for i, ev := range w.src.order {
		if strings.HasPrefix(ev, "content:") { // the pass for the layout comes after both and is not what this is about
			continue
		}
		seen++
		if strings.HasPrefix(ev, "attachments:") && first < 0 {
			first = i
		}
		if strings.HasPrefix(ev, "recipients:") && first >= 0 {
			t.Fatalf("a recipients read came after an attachments save: %v", w.src.order)
		}
	}
	if first < 0 || seen != 4 {
		t.Errorf("both passes ran: %v", w.src.order)
	}
}

func TestADatabaseThatCannotSaveTheRecipientsEndsTheRun(t *testing.T) {
	w := pendingWorld(t, 2)
	w.db.rcptSaveErr = errors.New("the database is gone")
	_, err := w.run(opts())
	if err == nil || !strings.Contains(err.Error(), "record the recipients") {
		t.Errorf("a database error is not a message that is skipped: %v", err)
	}
}
