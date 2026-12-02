package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

// RecipientsResult counts what the recipients part of a run did.
type RecipientsResult struct {
	Messages  int // messages whose recipients were read and stored
	Failed    int // messages whose recipients could not be read: they stay pending
	Gone      int // messages that vanished before their recipients were read
	Remaining int // messages that wait for the next run because the time slice of this one was used up
	Abandoned int // messages left because too many in a row could not be read: Outlook is probably not answering
	Waiting   int // messages left out of this run because they could not be read a few runs ago (see RetryMemory)
}

func (r *RecipientsResult) add(o RecipientsResult) {
	r.Messages += o.Messages
	r.Failed += o.Failed
	r.Gone += o.Gone
	r.Remaining += o.Remaining
	r.Abandoned += o.Abandoned
	r.Waiting += o.Waiting
}

// recipientFailuresInARow ends the recipients pass: when this many items in a row cannot be read, Outlook is most likely
// not answering, and going on would only fill the log. The rest stays pending for the next run.
const recipientFailuresInARow = 10

// readRecipients reads the recipients of the messages of a store whose recipients were never read: the messages that were
// indexed before version 0.1.4, and those whose item could not be opened when they were read. Who may see a message depends
// on them, so the pass runs before the attachments. It goes newest first, in a time slice like the attachments, and a
// message is done when its people are written; an interrupted run leaves the others pending.
func (e *Engine) readRecipients(ctx context.Context, st source.Store, left *int, res *Result, log *slog.Logger) error {
	pending, err := e.DB.PendingRecipients(ctx, st.Key)
	if err != nil {
		return fmt.Errorf("find the messages whose recipients are not read: %w", err)
	}
	if e.Opt.RecipientRetry != nil { // messages that failed a few runs ago wait, so that they do not stop every run
		kept := make([]model.PendingMessage, 0, len(pending))
		for _, p := range pending {
			if e.Opt.RecipientRetry.waiting(p.ID) {
				res.Recipients.Waiting++
				continue
			}
			kept = append(kept, p)
		}
		if n := len(pending) - len(kept); n > 0 {
			log.Info("messages whose recipients could not be read in an earlier run wait for their turn", "messages", n, "runs", recipientSkipRuns)
		}
		pending = kept
	}
	if e.Opt.Limit > 0 {
		if len(pending) > *left {
			log.Info("limit reached: the recipients of the newest messages are read in this run", "limit", e.Opt.Limit, "waiting", len(pending)-*left)
			pending = pending[:*left]
		}
		*left -= len(pending)
	}
	if len(pending) == 0 {
		return nil
	}
	log.Info("reading recipients", "messages", len(pending))

	r := &res.Recipients
	start := time.Now()
	lastLog := start
	sliceStart := e.now()
	failures := 0
	for i, p := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		if e.Opt.RecipientSlice > 0 && e.now().Sub(sliceStart) >= e.Opt.RecipientSlice {
			// the time of this run for recipients is used up: the rest waits, and the next run looks for new mail first
			r.Remaining += len(pending) - i
			log.Info("the time slice for recipients is used up, the rest follows in the next run", "messages_left", len(pending)-i)
			break
		}
		rs, err := e.Src.Recipients(ctx, st.Key, p.EntryID)
		switch {
		case errors.Is(err, source.ErrGone):
			r.Gone++ // the next scan sorts the message out
			failures = 0
			continue
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			// The message stays pending: the next run tries again. One bad item must not stop the others.
			r.Failed++
			failures++
			e.Opt.RecipientRetry.failed(p.ID)
			log.Warn("the recipients of a message could not be read", "message_id", p.ID, "error", err)
			if failures >= recipientFailuresInARow {
				r.Abandoned += len(pending) - i - 1
				log.Warn("reading recipients stops: too many messages in a row could not be read, the rest is tried again in the next run",
					"in_a_row", failures, "messages_left", len(pending)-i-1)
				return nil
			}
			continue
		}
		failures = 0
		e.Opt.RecipientRetry.forget(p.ID)
		a := model.AddressesOf(p.SenderEmail, rs.List)
		err = e.DB.SaveRecipients(ctx, p.ID, model.RecipientsUpdate{People: a.People, BccAddrs: a.Bcc, BccNames: rs.BccNames})
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				r.Gone++ // the message was removed from the index meanwhile
				continue
			}
			return fmt.Errorf("record the recipients of a message: %w", err)
		}
		r.Messages++
		if time.Since(lastLog) >= 30*time.Second {
			done := i + 1
			rate := float64(done) / time.Since(start).Seconds()
			eta := time.Duration(float64(len(pending)-done) / rate * float64(time.Second)).Round(time.Second)
			log.Info("recipients progress", "messages", done, "of", len(pending), "per_second", fmt.Sprintf("%.1f", rate), "eta", eta)
			lastLog = time.Now()
		}
		if e.Opt.Pause > 0 {
			select {
			case <-time.After(e.Opt.Pause):
			case <-ctx.Done():
			}
		}
	}
	log.Info("recipients read", "messages", r.Messages, "failed", r.Failed, "gone", r.Gone, "waiting", res.Recipients.Waiting)
	return nil
}
