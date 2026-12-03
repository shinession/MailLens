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
)

// addHTML adds a mail whose HTML is the given text; the pictures are what Outlook lists as its attachments that the
// HTML refers to.
func (w *world) addHTML(folder, entry string, received int, html string, in ...fakeInline) {
	w.add(folder, entry, "<"+entry+">", 1000, day(received), "text of "+entry)
	w.src.disp[entry] = fakeDisplay{format: 2, html: html, inline: in}
}

// picture is an attachment of Outlook that the HTML shows under the reference ref.
func picture(position int, name, ref, content string) fakeInline {
	return fakeInline{
		InlineImage: source.InlineImage{Position: position, FileName: name, Size: int64(len(content)), Kind: source.AttachFile, ContentID: ref, Refs: []string{ref}},
		data:        []byte(content),
	}
}

func (w *world) contentCalls() string { return strings.Join(w.src.dispCalls, ",") }

func TestTheLayoutAndThePicturesOfAMailAreStored(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, `<p>one <img src="cid:logo@x"> <img src="cid:chart@x"></p>`,
		picture(1, "logo.png", "logo@x", "LOGO BYTES"), picture(2, "chart.png", "chart@x", "CHART BYTES"))
	w.addHTML(`me\Inbox`, "m2", 2, `<p>two <img src="cid:logo@x"></p>`, picture(1, "logo.png", "logo@x", "LOGO BYTES"))
	r := w.mustRun(t, opts())

	c := r.Content
	if c.Messages != 2 || c.Pictures != 2 || c.Known != 1 || c.Failed != 0 || c.Bytes != int64(len("LOGO BYTES")+len("CHART BYTES")) {
		t.Errorf("%+v", c)
	}
	m1, m2 := w.row("m1"), w.row("m2")
	if !m1.contentDone || !strings.Contains(m1.html, "cid:chart@x") || !m2.contentDone || !strings.Contains(m2.html, "cid:logo@x") {
		t.Errorf("the HTML of both mails is kept: %q %q", m1.html, m2.html)
	}
	want := md5hex("LOGO BYTES") + ".png"
	if len(m1.inline) != 2 || m1.inline[0].ContentID != "logo@x" || m1.inline[0].UID != want || m1.inline[0].State != model.AttSaved ||
		m1.inline[1].ContentID != "chart@x" || m1.inline[1].UID != md5hex("CHART BYTES")+".png" {
		t.Errorf("the pictures of the first mail: %+v", m1.inline)
	}
	if len(m2.inline) != 1 || m2.inline[0].UID != want {
		t.Errorf("the second mail refers to the same file as the first: %+v", m2.inline)
	}
	if stored, staged := filesIn(t, dir); stored != 2 || staged != 0 {
		t.Errorf("two different files on the disk and nothing left in the staging folder: stored=%d staged=%d", stored, staged)
	}
}

func TestOnePictureCanAnswerSeveralReferences(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	both := picture(1, "image001.png", "a@x", "SAME")
	both.Refs = []string{"a@x", "image001.png@01d9"}
	w.addHTML(`me\Inbox`, "m1", 1, `<img src="cid:a@x"><img src="cid:image001.png@01d9">`, both)
	w.mustRun(t, opts())
	rows := w.row("m1").inline
	if len(rows) != 2 || rows[0].ContentID != "a@x" || rows[1].ContentID != "image001.png@01d9" || rows[0].UID != rows[1].UID || rows[0].UID == "" {
		t.Errorf("every reference gets a record, and they share the file: %+v", rows)
	}
}

func TestAPlainTextMailHasNoHTMLButItsRecipientsAreKept(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.add(`me\Inbox`, "m1", "<m1>", 100, day(1), "plain")
	list := []model.Recipient{{Kind: model.RcptTo, Name: "Jane Doe", Address: "jane@example.com"}, {Kind: model.RcptCc, Name: "Bob", Address: "bob@example.com"}}
	w.src.disp["m1"] = fakeDisplay{format: 1, rcpts: model.Recipients{List: list}}
	w.mustRun(t, opts())
	r := w.row("m1")
	if !r.contentDone || r.html != "" || len(r.inline) != 0 || len(r.shown) != 2 || r.shown[0].Name != "Jane Doe" || r.shown[1].Address != "bob@example.com" {
		t.Errorf("done=%v html=%q inline=%v shown=%v", r.contentDone, r.html, r.inline, r.shown)
	}
}

func TestRecipientsThatCannotBeReadKeepWhatTheIndexHas(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, "<p>x</p>")
	w.mustRun(t, opts())
	w.row("m1").shown = []model.Recipient{{Kind: model.RcptTo, Name: "Kept", Address: "kept@example.com"}}
	w.row("m1").contentDone = false
	d := w.src.disp["m1"]
	d.noRcpts = true
	w.src.disp["m1"] = d
	w.mustRun(t, opts())
	if r := w.row("m1"); !r.contentDone || len(r.shown) != 1 || r.shown[0].Name != "Kept" {
		t.Errorf("a recipient list that Outlook did not give must not wipe the one that is known: %v", r.shown)
	}
}

func TestWithoutAnAttachmentFolderTheContentPassDoesNothing(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, "<p>x</p>")
	r := w.mustRun(t, opts())
	if len(w.src.dispCalls) != 0 || w.row("m1").contentDone || r.Content.Messages != 0 {
		t.Errorf("the pictures need a place to go; without one the mail stays as text: %v %+v", w.src.dispCalls, r.Content)
	}
}

func TestReadingAMailInOutlookDoesNotReadItsLayoutAgain(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, `<img src="cid:a@x">`, picture(1, "a.png", "a@x", "A"))
	w.edit(`me\Inbox`, "m1", func(m *model.Meta) { m.Unread = true })
	w.mustRun(t, opts())
	if !w.row("m1").m.Unread || w.contentCalls() != "m1" {
		t.Fatalf("first run: unread=%v calls=%s", w.row("m1").m.Unread, w.contentCalls())
	}

	// reading the mail in Outlook moves its size by a few hundred bytes and clears the unread flag; the text is the same
	w.src.dispCalls, w.src.fetched = nil, nil
	w.edit(`me\Inbox`, "m1", func(m *model.Meta) {
		m.Unread, m.SizeBytes, m.ModifiedAt = false, m.SizeBytes+372, m.ModifiedAt.Add(time.Hour)
	})
	w.mustRun(t, opts())
	if len(w.src.fetched) != 1 {
		t.Fatalf("a changed size makes the mail be read again: %v", w.src.fetched)
	}
	if w.row("m1").m.Unread || len(w.src.dispCalls) != 0 || !w.row("m1").contentDone {
		t.Errorf("unread=%v content read again: %v", w.row("m1").m.Unread, w.src.dispCalls)
	}
}

func TestTheLayoutIsReadAgainWhenTheTextChanged(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, "<p>old</p>")
	w.mustRun(t, opts())

	w.src.dispCalls = nil
	w.src.content["m1"] = model.Content{Body: "edited text"}
	w.src.disp["m1"] = fakeDisplay{format: 2, html: "<p>edited text</p>"}
	w.edit(`me\Inbox`, "m1", func(m *model.Meta) { m.SizeBytes += 5000; m.ModifiedAt = m.ModifiedAt.Add(time.Hour) })
	w.mustRun(t, opts())
	if w.contentCalls() != "m1" || w.row("m1").html != "<p>edited text</p>" {
		t.Errorf("calls=%s html=%q", w.contentCalls(), w.row("m1").html)
	}
}

func TestUnreadIsFollowedWithoutReadingTheMail(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.add(`me\Inbox`, "m1", "<m1>", 100, day(1), "one")
	w.add(`me\Inbox`, "m2", "<m2>", 100, day(2), "two")
	w.edit(`me\Inbox`, "m1", func(m *model.Meta) { m.Unread = true })
	w.mustRun(t, opts())
	if !w.row("m1").m.Unread || w.row("m2").m.Unread {
		t.Fatalf("the read state is stored with the mail: %v %v", w.row("m1").m.Unread, w.row("m2").m.Unread)
	}

	// m1 is read and m2 is marked as unread again, and Outlook did not move the modification time of either
	w.src.fetched = nil
	w.edit(`me\Inbox`, "m1", func(m *model.Meta) { m.Unread = false })
	w.edit(`me\Inbox`, "m2", func(m *model.Meta) { m.Unread = true })
	r := w.mustRun(t, opts())
	if w.row("m1").m.Unread || !w.row("m2").m.Unread || r.Updated != 2 || len(w.src.fetched) != 0 {
		t.Errorf("only the read state moved, so the rows are updated and no mail is read: updated=%d fetched=%v", r.Updated, w.src.fetched)
	}
}

func TestAPictureThatCouldNotBeSavedIsRecordedAndTriedAgainOnRequest(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`me\Inbox`)
	bad := picture(2, "b.png", "b@x", "BAD")
	bad.saveErr = errors.New("the share is gone")
	w.addHTML(`me\Inbox`, "m1", 1, `<img src="cid:a@x"><img src="cid:b@x">`, picture(1, "a.png", "a@x", "GOOD"), bad)
	r := w.mustRun(t, opts())
	rows := w.row("m1").inline
	if r.Content.Messages != 1 || r.Content.Failed != 1 || len(rows) != 2 || rows[0].State != model.AttSaved || rows[1].State != model.AttError || rows[1].UID != "" {
		t.Fatalf("%+v rows=%+v", r.Content, rows)
	}
	if stored, staged := filesIn(t, dir); stored != 1 || staged != 0 {
		t.Errorf("only the good picture is kept, and no half file is left behind: stored=%d staged=%d", stored, staged)
	}

	w.src.dispCalls = nil
	w.mustRun(t, opts())
	if len(w.src.dispCalls) != 0 {
		t.Errorf("a message is done once it is written: %v", w.src.dispCalls)
	}
	o := opts()
	o.RetryFailed = true
	good := picture(2, "b.png", "b@x", "BAD") // the share is back
	w.src.disp["m1"] = fakeDisplay{format: 2, html: `<img src="cid:a@x"><img src="cid:b@x">`, inline: []fakeInline{picture(1, "a.png", "a@x", "GOOD"), good}}
	w.mustRun(t, o)
	if rows := w.row("m1").inline; w.contentCalls() != "m1" || len(rows) != 2 || rows[1].State != model.AttSaved {
		t.Errorf("with the retry option the mail is read again and the picture is kept: calls=%s rows=%+v", w.contentCalls(), rows)
	}
}

func TestProgramsAndLargeFilesAreNotSavedAsPictures(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.attach.MaxBytes = 10
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, `<img src="cid:a@x"><img src="cid:b@x"><img src="cid:c@x">`,
		picture(1, "a.exe", "a@x", "MZ"), picture(2, "b.png", "b@x", "0123456789ABCDEF"), picture(3, "c.png", "c@x", "tiny"))
	r := w.mustRun(t, opts())
	rows := w.row("m1").inline
	if len(rows) != 3 || rows[0].State != model.AttSkippedType || rows[1].State != model.AttSkippedSize || rows[2].State != model.AttSaved {
		t.Errorf("%+v", rows)
	}
	if r.Content.Skipped != 2 || r.Content.Pictures != 1 {
		t.Errorf("%+v", r.Content)
	}
	if stored, staged := filesIn(t, dir); stored != 1 || staged != 0 {
		t.Errorf("stored=%d staged=%d", stored, staged)
	}
}

func TestHTMLLongerThanTheLimitIsNotKeptAndItsPicturesAreNotSaved(t *testing.T) {
	w := newWorld()
	dir := w.withAttachments(t)
	w.folder(`me\Inbox`)
	big := `<p>` + strings.Repeat("x", 2000) + `<img src="cid:a@x"></p>`
	w.addHTML(`me\Inbox`, "m1", 1, big, picture(1, "a.png", "a@x", "PIC"))
	w.addHTML(`me\Inbox`, "m2", 2, `<p>small</p>`)
	o := opts() // BodyMaxChars is 1000
	r := w.mustRun(t, o)
	m1 := w.row("m1")
	if r.Content.TooLarge != 1 || r.Content.Messages != 2 || !m1.contentDone || m1.html != "" || len(m1.inline) != 0 || w.row("m2").html != "<p>small</p>" {
		t.Errorf("%+v html=%d inline=%v", r.Content, len(m1.html), m1.inline)
	}
	if stored, staged := filesIn(t, dir); stored != 0 || staged != 0 {
		t.Errorf("a picture of a layout that is not kept is not kept either: stored=%d staged=%d", stored, staged)
	}
}

func TestMessagesWhoseLayoutCannotBeReadWaitAndTheRestIsRead(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	for i := 1; i <= 5; i++ {
		w.addHTML(`me\Inbox`, fmt.Sprintf("m%d", i), i, fmt.Sprintf("<p>%d</p>", i))
	}
	w.src.dispErr["m4"] = errors.New("this item cannot be opened")
	r := w.mustRun(t, opts())
	if r.Content.Messages != 4 || r.Content.Failed != 1 || w.row("m4").contentDone || !w.row("m5").contentDone || !w.row("m1").contentDone {
		t.Errorf("one bad item does not stop the others: %+v", r.Content)
	}
	w.src.dispErr, w.src.dispCalls = map[string]error{}, nil
	r = w.mustRun(t, opts())
	if w.contentCalls() != "m4" || !w.row("m4").contentDone || r.Content.Messages != 1 {
		t.Errorf("the next run reads it: %s %+v", w.contentCalls(), r.Content)
	}
}

func TestTheContentPassStopsWhenManyInARowFailAndRemembersThem(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	for i := 1; i <= 30; i++ {
		w.addHTML(`me\Inbox`, fmt.Sprintf("m%d", i), i, "<p>x</p>")
	}
	for i := 21; i <= 30; i++ { // the newest ten
		w.src.dispErr[fmt.Sprintf("m%d", i)] = errors.New("this item cannot be opened")
	}
	o := opts()
	o.ContentRetry = NewRetryMemory()
	r := w.mustRun(t, o)
	if r.Content.Failed != contentFailuresInARow || r.Content.Abandoned != 20 || r.Content.Messages != 0 {
		t.Fatalf("run 1 stops at the ten: %+v", r.Content)
	}
	w.src.dispCalls = nil
	r = w.mustRun(t, o)
	if r.Content.Messages != 20 || r.Content.Waiting != 10 || r.Content.Failed != 0 || len(w.src.dispCalls) != 20 {
		t.Errorf("run 2 leaves the ten for later and reads the twenty behind them: %+v calls=%d", r.Content, len(w.src.dispCalls))
	}
}

func TestAMessageThatVanishedBeforeItsLayoutWasReadIsCounted(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	for i := 1; i <= 3; i++ {
		w.addHTML(`me\Inbox`, fmt.Sprintf("m%d", i), i, "<p>x</p>")
	}
	w.src.dispErr["m2"] = fmt.Errorf("%w: gone", source.ErrGone)
	r := w.mustRun(t, opts())
	if r.Content.Gone != 1 || r.Content.Messages != 2 || r.Content.Failed != 0 || w.row("m2").contentDone {
		t.Errorf("the message is left alone: the next scan removes it: %+v", r.Content)
	}
}

func TestATimeSliceLeavesTheRestOfTheLayoutForTheNextRun(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	for i := 1; i <= 6; i++ {
		w.addHTML(`me\Inbox`, fmt.Sprintf("m%d", i), i, "<p>x</p>")
	}
	o := opts()
	o.ContentSlice = 150 * time.Second
	// a clock that moves a minute every time it is read: the slice is used up after two messages
	tick := day(20)
	e := &Engine{Src: w.src, DB: w.db, Opt: o, Attach: w.attach, Now: func() time.Time { tick = tick.Add(time.Minute); return tick }}
	r, err := e.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Content.Messages != 2 || r.Content.Remaining != 4 || w.contentCalls() != "m6,m5" {
		t.Errorf("the newest two, and four are left for the next run: %+v calls=%s", r.Content, w.contentCalls())
	}
	w.src.dispCalls = nil
	r = w.mustRun(t, opts()) // no slice, as in "maillens sync"
	if r.Content.Messages != 4 || r.Content.Remaining != 0 || w.contentCalls() != "m4,m3,m2,m1" {
		t.Errorf("the next run does the rest: %+v calls=%s", r.Content, w.contentCalls())
	}
}

func TestALimitAlsoLimitsTheLayoutOfARun(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	for i := 1; i <= 3; i++ {
		w.addHTML(`me\Inbox`, fmt.Sprintf("m%d", i), i, "<p>x</p>")
	}
	w.mustRun(t, opts()) // the mails are stored first, without a place for pictures: their layout is not read yet
	w.withAttachments(t)
	o := opts()
	o.Limit = 2
	w.mustRun(t, o)
	if got := w.contentCalls(); got != "m3,m2" {
		t.Errorf("the layout of the two newest messages: %s", got)
	}
	w.src.dispCalls = nil
	w.mustRun(t, opts())
	if got := w.contentCalls(); got != "m1" {
		t.Errorf("the next run does the rest: %s", got)
	}
}

func TestADryRunReadsNoLayout(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, "<p>x</p>")
	o := opts()
	o.DryRun = true
	w.mustRun(t, o)
	if len(w.src.dispCalls) != 0 || w.db.contentSaves != 0 {
		t.Error("a dry run changes nothing")
	}
}

func TestAnInterruptedContentPassKeepsWhatWasRead(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	for i := 1; i <= 5; i++ {
		w.addHTML(`me\Inbox`, fmt.Sprintf("m%d", i), i, "<p>x</p>")
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.src.cancel, w.src.cancelAfterDisp = cancel, 3
	e := &Engine{Src: w.src, DB: w.db, Opt: opts(), Attach: w.attach}
	_, err := e.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("an interrupted run reports it: %v", err)
	}
	done := 0
	for i := 1; i <= 5; i++ {
		if w.row(fmt.Sprintf("m%d", i)).contentDone {
			done++
		}
	}
	if done != 2 || !w.row("m5").contentDone || !w.row("m4").contentDone {
		t.Errorf("the two messages read before the interruption are kept, the rest waits: %d", done)
	}
	w.src.cancelAfterDisp, w.src.dispCalls = 0, nil
	w.mustRun(t, opts())
	for i := 1; i <= 5; i++ {
		if !w.row(fmt.Sprintf("m%d", i)).contentDone {
			t.Errorf("m%d is read after the resume", i)
		}
	}
}

func TestADatabaseThatCannotSaveTheContentEndsTheRun(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addHTML(`me\Inbox`, "m1", 1, "<p>x</p>")
	w.db.contentSaveErr = errors.New("the database is gone")
	_, err := w.run(opts())
	if err == nil || !strings.Contains(err.Error(), "record the content") {
		t.Errorf("a database error is not a message that is skipped: %v", err)
	}
}

func TestTheContentIsReadAfterTheRecipientsAndTheAttachments(t *testing.T) {
	w := newWorld()
	w.withAttachments(t)
	w.folder(`me\Inbox`)
	w.addMail(`me\Inbox`, "m1", 1, file("a.txt", "a"))
	w.src.rcptErr["m1"] = errors.New("not now")
	w.src.disp["m1"] = fakeDisplay{format: 2, html: "<p>x</p>"}
	w.mustRun(t, opts())
	var kinds []string
	for _, ev := range w.src.order {
		kinds = append(kinds, ev[:strings.Index(ev, ":")])
	}
	if got := strings.Join(kinds, ","); got != "recipients,attachments,content" {
		t.Errorf("the order of the passes: %s", got)
	}
}
