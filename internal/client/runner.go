package client

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"maillens/internal/attach"
	"maillens/internal/engine"
	"maillens/internal/ingest"
	"maillens/internal/source"
	"maillens/internal/store"
)

// OpenSource opens the Outlook of this computer with the stores of the settings ("mailbox", and "pst" for the data
// files). The client uses Outlook as the person runs it: it never starts one itself.
type OpenSource func(stores []string, log *slog.Logger) (source.Source, error)

// Status is what the sync of the client is doing, for the window.
type Status struct {
	State        string      `json:"state"` // see the states below
	Detail       string      `json:"detail,omitempty"`
	Since        time.Time   `json:"since"`
	Next         time.Time   `json:"next,omitzero"`
	LastFinished time.Time   `json:"last_finished,omitzero"`
	Last         *RunSummary `json:"last,omitempty"`
}

// The states of the sync.
const (
	StateStarting   = "starting"
	StateSyncing    = "syncing"
	StateIdle       = "idle"
	StateOutlook    = "waiting_outlook" // Outlook is not running, or runs at another privilege level
	StateLocked     = "locked"          // another sync of the same mailbox runs (another computer, or a maillens with a config file)
	StateMismatch   = "mismatch"        // the index on the page belongs to another mailbox than this Outlook's
	StateError      = "error"
	StateNotAllowed = "not_allowed"
	StateSignedOut  = "signed_out"
	StateStopped    = "stopped"
)

// RunSummary is what the last run did.
type RunSummary struct {
	Added       int    `json:"added"`
	Updated     int    `json:"updated"`
	Moved       int    `json:"moved"`
	Deleted     int    `json:"deleted"`
	Failed      int    `json:"failed"`
	Unchanged   int    `json:"unchanged"`
	Attachments int    `json:"attachments"`      // new files saved
	Pictures    int    `json:"pictures"`         // new pictures saved
	Left        int    `json:"left"`             // messages whose recipients, attachments or layout wait for the next run
	Took        string `json:"took"`             // how long it took
	Blocked     int    `json:"blocked,omitzero"` // messages gone from Outlook that were not removed (a safeguard)
}

// runner keeps the mailbox in sync: it sets the mailbox up on the page, then syncs, waits, and syncs again, until it is
// stopped.
type runner struct {
	remote  *Remote
	set     Settings
	staging string
	open    OpenSource
	down    func(error) bool // Outlook is not there: not a failure, a state
	log     *slog.Logger
	// signedOut is called when the page no longer takes the token; the runner then stops.
	signedOut func()
	// idle is called after every run, with the runner between two runs (an update may be applied then).
	idle func()

	kick chan struct{}
	// firstRun is closed when the first run after the set up ended, whatever its outcome: the notice of unread mail starts
	// then, with an index that is as fresh as it gets
	firstRun     chan struct{}
	firstRunOnce sync.Once

	mu     sync.Mutex
	status Status
	box    ingest.Mailbox
}

func newRunner(remote *Remote, set Settings, staging string, open OpenSource, down func(error) bool, log *slog.Logger) *runner {
	return &runner{remote: remote, set: set, staging: staging, open: open, down: down, log: log, kick: make(chan struct{}, 1),
		firstRun: make(chan struct{}), status: Status{State: StateStarting, Since: time.Now()}}
}

// Status says what the runner is doing.
func (r *runner) Status() (Status, ingest.Mailbox) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.status, r.box
}

func (r *runner) setState(state, detail string, next time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status.State != state || r.status.Detail != detail {
		r.status.Since = time.Now()
	}
	r.status.State, r.status.Detail, r.status.Next = state, detail, next
}

// Kick starts a run now, or right after the one that is running.
func (r *runner) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

func (r *runner) request() ingest.MailboxRequest {
	req := ingest.MailboxRequest{Name: r.set.MailboxName, Mode: r.set.Mode, Attachments: r.set.Attachments}
	if req.Attachments == ingest.AttachFolder {
		req.Folder = r.set.sharedFolder()
	}
	return req
}

func shortText(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 400 {
		s = s[:400] + "..."
	}
	return s
}

// loop runs until ctx ends or the page no longer takes the token.
func (r *runner) loop(ctx context.Context) {
	defer r.setState(StateStopped, "", time.Time{})
	recipientRetry, contentRetry := engine.NewRetryMemory(), engine.NewRetryMemory()
	ready := false
	var policy ingest.Policy
	lastProblem := ""
	for {
		wait := 2 * time.Minute
		if !ready {
			box, err := r.remote.SetupMailbox(ctx, r.request())
			switch {
			case ctx.Err() != nil:
				return
			case errors.Is(err, ErrSignedOut):
				r.setState(StateSignedOut, "", time.Time{})
				if r.signedOut != nil {
					r.signedOut()
				}
				return
			case errors.Is(err, ErrNotAllowed):
				wait = 30 * time.Minute
				r.setState(StateNotAllowed, err.Error(), time.Now().Add(wait))
			case err != nil:
				r.note(&lastProblem, "the mailbox cannot be set up on the page", err)
				r.setState(StateError, shortText(err), time.Now().Add(wait))
			default:
				ready, policy = true, box.Policy
				r.mu.Lock()
				r.box = box
				r.mu.Unlock()
				r.log.Info("the mailbox is set up on the page", "number", box.Number, "mode", box.Mode, "attachments", box.Attachments)
			}
		}
		if ready {
			r.setState(StateSyncing, "", time.Time{})
			res, err := r.once(ctx, policy, recipientRetry, contentRetry)
			r.firstRunOnce.Do(func() { close(r.firstRun) })
			interval := time.Duration(max(policy.IntervalMinutes, 1)) * time.Minute
			switch {
			case ctx.Err() != nil:
				return
			case errors.Is(err, ErrSignedOut):
				r.setState(StateSignedOut, "", time.Time{})
				if r.signedOut != nil {
					r.signedOut()
				}
				return
			case errors.Is(err, ErrNoMailbox), errors.Is(err, ErrNotAllowed):
				ready, wait = false, 5*time.Second // set it up again: the page was restarted, or the person's access changed
				r.setState(StateStarting, "", time.Now().Add(wait))
			case errors.Is(err, ErrLease):
				wait = 5 * time.Second
				r.setState(StateIdle, "", time.Now().Add(wait))
			case errors.Is(err, store.ErrLocked):
				wait = interval
				r.setState(StateLocked, "", time.Now().Add(wait))
			case r.down != nil && r.down(err):
				r.note(&lastProblem, "waiting for Outlook", err)
				r.setState(StateOutlook, shortText(err), time.Now().Add(wait))
			case errors.Is(err, store.ErrMailboxMismatch):
				wait = interval
				r.note(&lastProblem, "the index on the page belongs to another mailbox", err)
				r.setState(StateMismatch, shortText(err), time.Now().Add(wait))
			case err != nil:
				r.note(&lastProblem, "the sync failed, trying again soon", err)
				r.setState(StateError, shortText(err), time.Now().Add(wait))
			default:
				lastProblem = ""
				wait = interval
				left := res.Attachments.Remaining + res.Recipients.Remaining + res.Content.Remaining
				if left > 0 {
					wait = 15 * time.Second // the recipients, the attachments or the layout are still to do
				}
				sum := &RunSummary{Added: res.Added, Updated: res.Updated, Moved: res.Moved, Deleted: res.Deleted, Failed: res.Failed,
					Unchanged: res.Unchanged, Attachments: res.Attachments.Saved, Pictures: res.Content.Pictures, Left: left,
					Took: res.Duration.Round(time.Second).String(), Blocked: res.DeletionsBlocked}
				r.mu.Lock()
				r.status.Last, r.status.LastFinished = sum, time.Now()
				r.mu.Unlock()
				r.setState(StateIdle, "", time.Now().Add(wait))
				r.log.Info("sync finished", "added", res.Added, "updated", res.Updated, "moved", res.Moved, "deleted", res.Deleted,
					"failed", res.Failed, "attachment_files", res.Attachments.Saved, "left", left, "took", res.Duration.Round(time.Millisecond).String())
			}
		}
		if r.idle != nil {
			r.idle()
		}
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
		case <-time.After(wait):
		}
	}
}

// note logs a problem when it begins and when its text changes, not at every try.
func (r *runner) note(last *string, what string, err error) {
	if t := shortText(err); t != *last {
		r.log.Warn(what, "error", err)
		*last = t
	}
}

// once is one run: Outlook, the lock on the page, and the engine.
func (r *runner) once(ctx context.Context, p ingest.Policy, recipientRetry, contentRetry *engine.RetryMemory) (engine.Result, error) {
	stores := []string{"mailbox"}
	if r.set.PST {
		stores = append(stores, "pst")
	}
	src, err := r.open(stores, r.log)
	if err != nil {
		return engine.Result{}, err
	}
	defer src.Close()
	release, err := r.remote.Lock(ctx)
	if err != nil {
		return engine.Result{}, err
	}
	defer release()

	opt := engine.Options{
		MirrorDeletions: p.MirrorDeletions, MassDeletePercent: p.MassDeletePercent, MassDeleteMin: p.MassDeleteMin,
		SkipDuplicates: p.SkipDuplicates, Pause: time.Duration(p.PauseMS) * time.Millisecond, BodyMaxChars: max(p.BodyMaxChars, 1000),
		BatchSize: max(p.BatchSize, 1), Incremental: p.Incremental, WatermarkOverlap: time.Duration(p.WatermarkOverlapMinutes) * time.Minute,
		FullScanEvery: time.Duration(p.FullScanHours) * time.Hour, CheckCounts: p.CheckFolderCounts,
		RecipientRetry: recipientRetry, ContentRetry: contentRetry,
	}
	opt.AttachmentSlice = time.Duration(p.SliceMinutes) * time.Minute
	opt.RecipientSlice, opt.ContentSlice = opt.AttachmentSlice, opt.AttachmentSlice
	e := &engine.Engine{Src: src, DB: r.remote, Log: r.log, Opt: opt}
	skip := map[string]bool{}
	for _, t := range p.SkipTypes {
		skip[attach.NormalizeType(t)] = true
	}
	maxBytes := int64(p.MaxSizeMB) << 20
	if up := int64(p.MaxUploadMB) << 20; r.set.Attachments == ingest.AttachServer && up > 0 && (maxBytes == 0 || up < maxBytes) {
		maxBytes = up // a file the page would refuse is not uploaded at all
	}
	switch r.set.Attachments {
	case ingest.AttachServer:
		files, err := NewFiles(ctx, r.remote, r.staging)
		if err != nil {
			return engine.Result{}, err
		}
		// the free space is the page's (Files.FreeBytes): saving stops, and waits, before the page would refuse the files
		e.Attach = &engine.Attachments{Files: files, SkipTypes: skip, MaxBytes: maxBytes, MinFree: int64(p.MinFreeMB) << 20}
	case ingest.AttachFolder:
		dir, err := attach.Open(filepath.Clean(r.set.Folder))
		if err != nil {
			r.log.Error("the attachment folder cannot be used: attachments are not saved in this run", "error", err)
		} else {
			e.Attach = &engine.Attachments{Files: dir, SkipTypes: skip, MaxBytes: maxBytes, MinFree: int64(p.MinFreeMB) << 20}
		}
	}
	return e.Run(ctx)
}
