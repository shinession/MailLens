package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"maillens/internal/attach"
	"maillens/internal/config"
	"maillens/internal/engine"
	"maillens/internal/model"
	"maillens/internal/source/outlook"
	"maillens/internal/store"
	"maillens/internal/store/pg"
)

// background is the thread of "serve" that keeps the index up to date: it syncs, waits, and syncs again. Outlook not
// running (or running at another privilege level) is a normal state, not an error: the thread says so once and tries
// again every few minutes.
type background struct {
	cfg  *config.Config
	db   *pg.DB
	log  *slog.Logger
	hold outlookHolder
	// retry makes the messages whose recipients cannot be read wait for a few runs instead of stopping every one of them
	retry *engine.RetryMemory
	// contentRetry does the same for the messages whose layout and pictures cannot be read
	contentRetry *engine.RetryMemory

	mu  sync.Mutex
	act model.SyncActivity
}

func newBackground(cfg *config.Config, db *pg.DB, log *slog.Logger) *background {
	return &background{cfg: cfg, db: db, log: log, retry: engine.NewRetryMemory(), contentRetry: engine.NewRetryMemory(), act: model.SyncActivity{Enabled: true, State: "starting", Since: time.Now()}}
}

// Activity says what the thread is doing, for the page.
func (b *background) Activity() model.SyncActivity {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.act
}

func (b *background) set(state, detail string, next time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.act.State != state || b.act.Detail != detail {
		b.act.Since = time.Now()
	}
	b.act.State, b.act.Detail, b.act.Next = state, detail, next
}

func (b *background) finished() {
	b.mu.Lock()
	b.act.LastFinished = time.Now()
	b.mu.Unlock()
}

// oneLine makes an error text fit on a line of the page.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s = s[:n] + "..."
	}
	return s
}

// problem reports a state that is not a failure of the program: it is logged when it begins and when its text changes,
// not on every try.
func (b *background) problem(last *string, state string, err error, next time.Time) {
	text := oneLine(err.Error(), 400)
	if *last != text {
		b.log.Warn(state, "error", err)
		*last = text
	} else {
		b.log.Debug(state, "error", err)
	}
	b.set(state, text, next)
}

func (b *background) loop(ctx context.Context) {
	defer b.hold.close() // an Outlook that this program started ends with its last client
	defer b.set("stopped", "", time.Time{})

	interval := time.Duration(b.cfg.Sync.IntervalMinutes) * time.Minute
	retryAfter := min(interval, 2*time.Minute)
	var lastProblem string
	var lastGC time.Time
	for {
		b.set("syncing", "", time.Time{})
		opt := engineOptions(b.cfg)
		opt.AttachmentSlice = time.Duration(b.cfg.Attachments.SliceMinutes) * time.Minute
		opt.RecipientSlice = opt.AttachmentSlice // the same time for each of the three background passes
		opt.ContentSlice = opt.AttachmentSlice
		opt.RecipientRetry = b.retry
		opt.ContentRetry = b.contentRetry
		res, err := syncOnce(ctx, b.db, b.cfg, b.log, opt, &b.hold)
		wait := interval
		next := func() time.Time { return time.Now().Add(wait) }
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, store.ErrLocked):
			b.log.Info("another sync is running, trying again later")
			b.set("waiting", "another sync is running on this database", next())
		case errors.Is(err, outlook.ErrUnavailable):
			wait = retryAfter
			b.problem(&lastProblem, "waiting for Outlook", err, next())
		case errors.Is(err, store.ErrMailboxMismatch):
			b.problem(&lastProblem, "blocked: the schema belongs to another mailbox", err, next())
		case err != nil:
			wait = retryAfter
			b.log.Error("sync failed, trying again soon", "error", err, "retry_in", retryAfter.String())
			lastProblem = ""
			b.set("error", oneLine(err.Error(), 400), next())
		default:
			lastProblem = ""
			b.log.Info("sync finished", "added", res.Added, "updated", res.Updated, "moved", res.Moved, "deleted", res.Deleted,
				"unchanged", res.Unchanged, "duplicates", res.Duplicates, "senders_filled", res.SendersFilled, "failed", res.Failed, "full_folders", res.FullFolders, "change_folders", res.ChangeFolders,
				"recipients_read", res.Recipients.Messages, "recipients_messages_left", res.Recipients.Remaining+res.Recipients.Abandoned,
				"recipients_waiting", res.Recipients.Waiting,
				"content_read", res.Content.Messages, "content_messages_left", res.Content.Remaining+res.Content.Abandoned, "content_waiting", res.Content.Waiting,
				"attachment_files", res.Attachments.Saved, "attachment_messages_left", res.Attachments.Remaining, "took", res.Duration.Round(time.Millisecond).String())
			b.finished()
			if res.Attachments.Remaining > 0 || res.Recipients.Remaining > 0 || res.Content.Remaining > 0 {
				wait = 15 * time.Second // the recipients, the attachments or the layout are still to do: look for new mail, and carry on
			}
			b.set("idle", "", next())
			lastGC = b.maybeGC(ctx, lastGC)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// maybeGC removes the attachment files that no message refers to any more, once every attachments.gc_interval_hours.
func (b *background) maybeGC(ctx context.Context, last time.Time) time.Time {
	a := b.cfg.Attachments
	if a.Dir == "" || a.GCIntervalHours == 0 || (!last.IsZero() && time.Since(last) < time.Duration(a.GCIntervalHours)*time.Hour) {
		return last
	}
	res, err := runGC(ctx, b.db, b.cfg, attach.GCOptions{MinAge: time.Duration(a.GCMinAgeHours) * time.Hour})
	switch {
	case ctx.Err() != nil:
		return last
	case errors.Is(err, store.ErrLocked):
		return last // another run holds the lock: try again after the next sync
	case err != nil:
		b.log.Error("the clean up of the attachment folder failed", "error", err)
	default:
		b.log.Info("attachment folder cleaned up", "unreferenced", res.Orphans, "removed", res.Removed, "freed_megabytes", res.Freed>>20,
			"already_gone", res.Missing, "could_not_remove", res.Stray, "temp_files", res.TempRemoved)
	}
	return time.Now()
}
