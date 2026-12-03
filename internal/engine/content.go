package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"
	"unicode/utf8"

	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

// ContentResult counts what the content part of a run did.
type ContentResult struct {
	Messages  int   // messages whose layout, recipients and pictures were read and stored
	Pictures  int   // pictures stored that were not in the attachment folder yet
	Known     int   // pictures whose file was in the folder already (a signature that a thousand mails carry is kept once)
	Skipped   int   // pictures that were not saved: the file type, the size, or not a file
	Failed    int   // messages that could not be read, and pictures that could not be saved
	Gone      int   // messages that vanished before they were read
	TooLarge  int   // messages whose HTML is longer than sync.body_max_chars and is not kept: they are shown as text
	Remaining int   // messages that wait for the next run because the time slice of this one was used up
	Abandoned int   // messages left because too many in a row could not be read: Outlook is probably not answering
	Waiting   int   // messages left out of this run because they could not be read a few runs ago (see RetryMemory)
	Bytes     int64 // the size of the new pictures
}

func (r *ContentResult) add(o ContentResult) {
	r.Messages += o.Messages
	r.Pictures += o.Pictures
	r.Known += o.Known
	r.Skipped += o.Skipped
	r.Failed += o.Failed
	r.Gone += o.Gone
	r.TooLarge += o.TooLarge
	r.Remaining += o.Remaining
	r.Abandoned += o.Abandoned
	r.Waiting += o.Waiting
	r.Bytes += o.Bytes
}

// contentFailuresInARow ends the content pass the way recipientFailuresInARow ends the recipients pass.
const contentFailuresInARow = 10

// readContent reads, for the messages of a store that were not read this way yet, what the page needs to show them the way
// Outlook does: the HTML, who they went to with names and addresses, and the pictures their HTML shows inside its text.
// The pictures are saved in the attachment folder (once for each distinct file), so the pass needs it: without it the mail
// is shown as text. It goes newest first, in a time slice like the attachments, and a message is done when its content is
// written; an interrupted run leaves the others pending.
func (e *Engine) readContent(ctx context.Context, st source.Store, left *int, res *Result, log *slog.Logger) error {
	a := e.Attach
	if a == nil || a.Files == nil {
		return nil
	}
	pending, err := e.DB.PendingContent(ctx, st.Key, e.Opt.RetryFailed)
	if err != nil {
		return fmt.Errorf("find the messages whose content is not read: %w", err)
	}
	if e.Opt.ContentRetry != nil { // messages that failed a few runs ago wait, so that they do not stop every run
		kept := make([]model.PendingMessage, 0, len(pending))
		for _, p := range pending {
			if e.Opt.ContentRetry.waiting(p.ID) {
				res.Content.Waiting++
				continue
			}
			kept = append(kept, p)
		}
		if n := len(pending) - len(kept); n > 0 {
			log.Info("messages whose content could not be read in an earlier run wait for their turn", "messages", n, "runs", recipientSkipRuns)
		}
		pending = kept
	}
	if e.Opt.Limit > 0 {
		if len(pending) > *left {
			log.Info("limit reached: the content of the newest messages is read in this run", "limit", e.Opt.Limit, "waiting", len(pending)-*left)
			pending = pending[:*left]
		}
		*left -= len(pending)
	}
	if len(pending) == 0 {
		return nil
	}
	log.Info("reading the layout and pictures of messages", "messages", len(pending))

	r := &res.Content
	start := time.Now()
	lastLog := start
	sliceStart := e.now()
	failures := 0
	for i, p := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Opt.ContentSlice > 0 && e.now().Sub(sliceStart) >= e.Opt.ContentSlice {
			// the time of this run for content is used up: the rest waits, and the next run looks for new mail first
			r.Remaining += len(pending) - i
			log.Info("the time slice for layout and pictures is used up, the rest follows in the next run", "messages_left", len(pending)-i)
			break
		}
		if i%20 == 0 {
			if err := e.checkFreeSpace(a); err != nil {
				return err
			}
		}
		ok, err := e.readMessageContent(ctx, st, p, r, log)
		if err != nil {
			return err
		}
		if ok {
			failures = 0
			e.Opt.ContentRetry.forget(p.ID)
		} else {
			failures++
			e.Opt.ContentRetry.failed(p.ID)
			if failures >= contentFailuresInARow {
				r.Abandoned += len(pending) - i - 1
				log.Warn("reading the layout and pictures stops: too many messages in a row could not be read, the rest is tried again in the next run",
					"in_a_row", failures, "messages_left", len(pending)-i-1)
				return nil
			}
		}
		if time.Since(lastLog) >= 30*time.Second {
			done := i + 1
			rate := float64(done) / time.Since(start).Seconds()
			eta := time.Duration(float64(len(pending)-done) / rate * float64(time.Second)).Round(time.Second)
			log.Info("content progress", "messages", done, "of", len(pending), "new_pictures", r.Pictures, "known_pictures", r.Known,
				"megabytes", r.Bytes>>20, "per_second", fmt.Sprintf("%.1f", rate), "eta", eta)
			lastLog = time.Now()
		}
		if e.Opt.Pause > 0 {
			select {
			case <-time.After(e.Opt.Pause):
			case <-ctx.Done():
			}
		}
	}
	log.Info("layout and pictures read", "messages", r.Messages, "new_pictures", r.Pictures, "known_pictures", r.Known, "skipped", r.Skipped,
		"failed", r.Failed, "too_large", r.TooLarge, "megabytes", r.Bytes>>20, "waiting", r.Waiting)
	return nil
}

// readMessageContent reads one message and writes what it learned. ok is false when the message could not be read, which
// is counted against the pass; a message that vanished is not a failure. A returned error stops the pass.
func (e *Engine) readMessageContent(ctx context.Context, st source.Store, p model.PendingMessage, r *ContentResult, log *slog.Logger) (ok bool, err error) {
	a := e.Attach
	reason := map[int]string{} // why a picture was left alone, by position
	var staged []string
	defer func() {
		for _, t := range staged {
			a.Files.Discard(t) // what was not committed (a failed run, or a mail whose HTML is not kept)
		}
	}()
	want := func(img source.InlineImage) (string, bool) {
		typ := fileTypeOf(source.Attachment{FileName: img.FileName, Kind: img.Kind})
		switch {
		case a.SkipTypes[typ]:
			reason[img.Position] = model.AttSkippedType
			return "", false
		case a.MaxBytes > 0 && img.Size > a.MaxBytes:
			reason[img.Position] = model.AttSkippedSize
			return "", false
		}
		tmp, err := a.Files.TempPath()
		if err != nil {
			reason[img.Position] = model.AttError
			return "", false
		}
		staged = append(staged, tmp)
		return tmp, true
	}

	d, derr := e.Src.Display(ctx, st.Key, p.EntryID, want)
	switch {
	case errors.Is(derr, source.ErrGone):
		r.Gone++ // the next scan sorts the message out
		return true, nil
	case ctx.Err() != nil:
		return false, ctx.Err()
	case derr != nil:
		// Leave the message pending: the next run tries again. One bad item must not stop the others.
		r.Failed++
		log.Warn("the layout and pictures of a message could not be read", "message_id", p.ID, "error", derr)
		return false, nil
	}

	upd := model.ContentUpdate{Recipients: d.Recipients.List, RecipientsRead: d.RecipientsRead}
	if e.htmlTooLarge(d.HTML) {
		// the mail is shown as text; its pictures are not kept for a layout that is not there
		r.TooLarge++
		log.Debug("the HTML of a message is longer than the limit and is not kept", "message_id", p.ID)
	} else {
		upd.HTML = d.HTML
		sort.Slice(d.Inline, func(i, j int) bool { return d.Inline[i].Position < d.Inline[j].Position })
		for _, o := range d.Inline {
			upd.Inline = append(upd.Inline, e.inlineRows(o, reason, a, r, log, p.ID)...)
		}
	}
	if err := e.DB.SaveContent(ctx, p.ID, upd); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			r.Gone++ // the message was removed from the index meanwhile
			return true, nil
		}
		return false, fmt.Errorf("record the content of a message: %w", err)
	}
	r.Messages++
	return true, nil
}

// htmlTooLarge says whether the HTML of a message is longer than the limit of the body (sync.body_max_chars).
func (e *Engine) htmlTooLarge(html string) bool {
	max := e.Opt.BodyMaxChars
	return max > 0 && len(html) > max && utf8.RuneCountInString(html) > max
}

// inlineRows turns what happened to one picture into the records of the references that it answers, and stores the file.
func (e *Engine) inlineRows(o source.InlineOutcome, reason map[int]string, a *Attachments, r *ContentResult, log *slog.Logger, id int64) []model.InlineRow {
	row := model.InlineRow{Position: o.Position, FileName: o.FileName, Size: o.Size}
	switch {
	case o.Saved:
		stored, err := a.Files.Commit(o.Dest, fileTypeOf(source.Attachment{FileName: o.FileName, Kind: o.Kind}))
		if err != nil {
			row.State = model.AttError
			r.Failed++
			log.Warn("a picture of a message could not be stored", "message_id", id, "error", err)
			break
		}
		row.UID, row.MD5, row.Type, row.Size, row.State = stored.UID, stored.MD5, stored.Type, stored.Size, model.AttSaved
		if stored.New {
			r.Pictures++
			r.Bytes += stored.Size
		} else {
			r.Known++
		}
	case o.Err != nil:
		row.State = model.AttError
		r.Failed++
		log.Warn("Outlook could not save a picture of a message", "message_id", id, "error", o.Err)
	case o.Kind == source.AttachLink:
		row.State = model.AttLink
		r.Skipped++
	case reason[o.Position] != "":
		row.State = reason[o.Position]
		if row.State == model.AttError {
			r.Failed++
		} else {
			r.Skipped++
		}
	default: // an item inside the mail, or an object: not a file that can be a picture
		row.State = model.AttSkippedType
		r.Skipped++
	}
	rows := make([]model.InlineRow, 0, len(o.Refs))
	for _, ref := range o.Refs {
		row.ContentID = ref
		rows = append(rows, row)
	}
	return rows
}
