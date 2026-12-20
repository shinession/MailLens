// Package engine synchronises the index with the mailbox: it scans Outlook, compares the scan with the stored
// messages, reads the text of what is new, removes what is gone, reads the recipients of the messages that have none
// read yet, saves the attachments, and reads the layout and the pictures of the mail. Outlook and the database
// are reached through the interfaces of internal/source and internal/store, so the logic is tested with fakes.
//
// A run is resumable by construction: everything it writes is durable batch by batch, and the next run compares
// again, so it carries on with what is still missing.
package engine

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"time"

	"maillens/internal/attach"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

// Options controls one run.
type Options struct {
	Limit             int           // read at most this many messages (and save the attachments of as many) in this run, 0 for all
	FolderFilter      string        // only folders whose path contains this text, for a partial run
	StoreFilter       string        // only stores whose key or name contains this text
	RetryFailed       bool          // read again the messages and attachments that could not be read last time
	MirrorDeletions   bool          // remove stored messages whose item is gone from Outlook
	MassDeletePercent int           // see massDelete
	MassDeleteMin     int           //
	AllowMassDelete   bool          // apply a mass deletion anyway
	SkipDuplicates    bool          // do not index an item when the index holds the same mail already (a copy in a .pst, a second delivery)
	DryRun            bool          // scan and compare, change nothing
	Pause             time.Duration // after every message read, to keep Outlook responsive
	BodyMaxChars      int           // longer bodies are cut
	BatchSize         int           // messages per database write

	// Incremental reads only what changed since the watermark of a folder. A folder is still scanned completely when it
	// has no watermark, when its item count changed (CheckCounts), when the index no longer holds what the last run left
	// in it, and when its last complete scan is older than FullScanEvery (0: every run scans completely).
	Incremental      bool
	WatermarkOverlap time.Duration // a scan for changes starts this long before the watermark
	FullScanEvery    time.Duration
	CheckCounts      bool
	Full             bool // scan every folder completely in this run

	// AttachmentSlice stops saving attachments after this long in a run and leaves the rest pending, so that a long first
	// run over an index that is already full does not keep new mail waiting. 0 for no limit.
	AttachmentSlice time.Duration
	// RecipientSlice does the same for reading the recipients of the messages that were indexed without them.
	RecipientSlice time.Duration
	// RecipientRetry is kept by a program that runs the engine again and again (the background sync). It makes the
	// messages whose recipients cannot be read wait for a few runs instead of stopping every run. nil: no memory.
	RecipientRetry *RetryMemory
	// ContentSlice and ContentRetry are the same for reading the layout and the pictures of the messages (the content pass).
	ContentSlice time.Duration
	ContentRetry *RetryMemory
}

// Attachments is where and how the attachments are saved. The engine saves none without it.
type Attachments struct {
	Files     AttachmentFiles
	SkipTypes map[string]bool // lower case file types that are not saved
	MaxBytes  int64           // larger attachments are not saved, 0 for no limit
	MinFree   int64           // saving stops when the disk has less free space than this
}

// AttachmentFiles is the attachment folder (internal/attach implements it).
type AttachmentFiles interface {
	// TempPath returns a new path in the staging folder, for Outlook to save an attachment into.
	TempPath() (string, error)
	// Commit hashes a staged file and moves it to its place, unless the folder holds that file already.
	Commit(tmp, fileType string) (attach.Stored, error)
	// Discard removes a staged file.
	Discard(tmp string)
	FreeBytes() (int64, error)
}

var _ AttachmentFiles = (*attach.Dir)(nil)

// AttachResult counts what the attachment part of a run did.
type AttachResult struct {
	Messages  int   // messages whose attachments were looked at
	Saved     int   // files stored that were not in the folder yet
	Known     int   // attachments whose file was in the folder already
	Skipped   int   // not saved: the file type, the size, or a link
	Failed    int   // could not be saved
	Gone      int   // messages that vanished before their attachments were read
	Bytes     int64 // size of the new files
	Remaining int   // messages whose attachments wait for the next run because the time slice of this one was used up
}

func (r *AttachResult) add(o AttachResult) {
	r.Messages += o.Messages
	r.Saved += o.Saved
	r.Known += o.Known
	r.Skipped += o.Skipped
	r.Failed += o.Failed
	r.Gone += o.Gone
	r.Bytes += o.Bytes
	r.Remaining += o.Remaining
}

// Result counts what a run did.
type Result struct {
	Added            int // new messages stored
	Updated          int // messages read again, plus messages whose flags or folder were updated
	Moved            int
	Deleted          int
	Failed           int // items that could not be read (stored without a body)
	Skipped          int // items that vanished between the scan and the read
	Duplicates       int // new items that were not indexed: the index holds the same mail already, in another store or in this one (SkipDuplicates)
	SendersFilled    int // stored messages that got the sender address they lacked
	DeletionsBlocked int // stored messages that were not removed because of a safeguard or the setting
	Unchanged        int
	ScanErrors       int // folders that could not be listed or scanned: the run is incomplete
	FullFolders      int // folders that were scanned completely
	ChangeFolders    int // folders that were only scanned for what changed since their watermark
	Recipients       RecipientsResult
	Attachments      AttachResult
	Content          ContentResult
	Duration         time.Duration
}

func (r *Result) add(o Result) {
	r.ScanErrors += o.ScanErrors
	r.Added += o.Added
	r.Updated += o.Updated
	r.Moved += o.Moved
	r.Deleted += o.Deleted
	r.Failed += o.Failed
	r.Skipped += o.Skipped
	r.Duplicates += o.Duplicates
	r.SendersFilled += o.SendersFilled
	r.DeletionsBlocked += o.DeletionsBlocked
	r.Unchanged += o.Unchanged
	r.FullFolders += o.FullFolders
	r.ChangeFolders += o.ChangeFolders
	r.Recipients.add(o.Recipients)
	r.Attachments.add(o.Attachments)
	r.Content.add(o.Content)
}

// Engine runs the synchronisation.
type Engine struct {
	Src    source.Source
	DB     store.Writer
	Log    *slog.Logger
	Opt    Options
	Attach *Attachments     // nil: attachments are not saved
	Now    func() time.Time // the clock, for tests
}

func (e *Engine) log() *slog.Logger {
	if e.Log != nil {
		return e.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) batchSize() int {
	if e.Opt.BatchSize > 0 {
		return e.Opt.BatchSize
	}
	return 50
}

// storeRank orders the stores of a run: the primary mailbox, which has the recent mail, before the data files.
func storeRank(st source.Store) int {
	if st.Kind == "mailbox" {
		return 0
	}
	return 1
}

// Run synchronises every store, the primary mailbox first so that recent mail is searchable early. It carries on with
// the next store when one fails, and returns the first error.
func (e *Engine) Run(ctx context.Context) (Result, error) {
	started := e.now()
	e.Opt.RecipientRetry.nextRun()
	e.Opt.ContentRetry.nextRun()
	var total Result
	stores, err := e.Src.Stores(ctx)
	if err != nil {
		return total, fmt.Errorf("list the stores: %w", err)
	}
	slices.SortStableFunc(stores, func(a, b source.Store) int { return storeRank(a) - storeRank(b) })
	if err := e.checkMailbox(ctx, stores); err != nil {
		return total, err
	}
	var firstErr error
	synced := 0
	// with a limit: how many messages the rest of the run may still read, read the recipients of, and save the attachments of
	b := budget{read: e.Opt.Limit, recipients: e.Opt.Limit, attachments: e.Opt.Limit, content: e.Opt.Limit}
	for _, st := range stores {
		if e.Opt.StoreFilter != "" && !containsFold(st.Key+" "+st.DisplayName, e.Opt.StoreFilter) {
			continue
		}
		synced++
		r, err := e.syncStore(ctx, st, &b)
		total.add(r)
		if err != nil {
			e.log().Error("a store was not fully synchronised", "store", st.Key, "error", err)
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", st.Key, err)
			}
			if ctx.Err() != nil {
				break
			}
		}
	}
	if synced == 0 && firstErr == nil {
		firstErr = errors.New("no store to index: Outlook has no primary mailbox or attached .pst file that matches the settings (outlook.stores) and the filter")
	}
	total.Duration = e.now().Sub(started)
	if !e.Opt.DryRun {
		e.record(ctx, started, total, firstErr)
	}
	return total, firstErr
}

// checkMailbox stops the run when the schema belongs to another mailbox: two mailboxes in one schema would mix their
// mail on the search page and mirror each other's deletions. The data files of a profile belong to the mailbox of that
// profile, so the check does not depend on the store filter.
func (e *Engine) checkMailbox(ctx context.Context, stores []source.Store) error {
	for _, st := range stores {
		if st.Kind != "mailbox" {
			continue
		}
		if err := e.DB.BindMailbox(ctx, st.Key, !e.Opt.DryRun); err != nil {
			if errors.Is(err, store.ErrMailboxMismatch) {
				return err
			}
			return fmt.Errorf("check which mailbox the schema belongs to: %w", err)
		}
		return nil
	}
	return nil
}

// record writes the summary of the run, also when the run was interrupted.
func (e *Engine) record(ctx context.Context, started time.Time, r Result, runErr error) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	note := ""
	switch {
	case runErr != nil:
		note = shorten(runErr.Error(), 500)
	case r.ScanErrors > 0:
		note = fmt.Sprintf("%d folder(s) could not be scanned; see the log", r.ScanErrors)
	case r.DeletionsBlocked > 0:
		note = fmt.Sprintf("%d message(s) were not removed from the index; see the log", r.DeletionsBlocked)
	}
	err := e.DB.RecordRun(rctx, model.RunRecord{
		StartedAt: started, FinishedAt: e.now(), Kind: "sync",
		Added: r.Added, Updated: r.Updated, Moved: r.Moved, Deleted: r.Deleted, Failed: r.Failed, Note: note,
	})
	if err != nil {
		e.log().Warn("the run could not be recorded", "error", err)
	}
}

// ItemRule numbers the rule about which items of a folder are read. It goes up when a version reads items that the one before
// it left out: they were not modified since, and the number of items of the folder did not change, so only a complete scan
// finds them, and the first run of that version makes one. 0: mail only (IPM.Note, before 0.3.4); 1: every kind of item.
const ItemRule = 1

// folderScan is how one folder was scanned in a run.
type folderScan struct {
	folder   source.Folder
	prior    model.ScanState
	hasPrior bool
	ok       bool      // the scan succeeded
	full     bool      // the folder was scanned completely
	count    int       // Outlook's item count before the scan, -1 when unknown
	maxMod   time.Time // the newest modification time among the mail items read
	read     int       // rows read
}

// budget is what the rest of a run with a limit may still do, counted over all stores.
type budget struct {
	read, recipients, attachments, content int
}

func (e *Engine) syncStore(ctx context.Context, st source.Store, b *budget) (Result, error) {
	var res Result
	log := e.log().With("store", st.Key)
	scanStart := e.now().UTC()

	folders, ferr := e.Src.Folders(ctx, st)
	partial := false
	if ferr != nil {
		if !errors.Is(ferr, source.ErrPartial) {
			return res, fmt.Errorf("list the folders: %w", ferr)
		}
		partial = true
		res.ScanErrors++
		log.Warn("the list of folders is incomplete: nothing will be deleted from this store in this run", "error", ferr)
	}
	folders = filterFolders(folders, e.Opt.FolderFilter, func(f source.Folder) string { return f.Path })

	// what the index holds, and what the earlier scans of the folders left behind
	known, err := e.DB.Known(ctx, st.Key)
	if err != nil {
		return res, fmt.Errorf("read the stored messages: %w", err)
	}
	known = filterKnown(known, e.Opt.FolderFilter)
	indexed := map[string]int{}
	for _, k := range known {
		indexed[k.FolderPath]++
	}
	var states map[string]model.ScanState
	if e.Opt.Incremental {
		if states, err = e.DB.ScanStates(ctx, st.Key); err != nil {
			log.Warn("the scan states could not be read: every folder is scanned completely in this run", "error", err)
			states = nil
		}
	}

	// 1. scan the folders: completely, or for what changed since their watermark
	current := make(map[string]model.Meta, 1024)
	scans := make([]*folderScan, 0, len(folders))
	for _, f := range folders {
		fs := &folderScan{folder: f, count: -1}
		fs.prior, fs.hasPrior = states[f.Path]
		scans = append(scans, fs)
		if err := e.scanOne(ctx, fs, indexed[f.Path], known, current, scanStart, log); err != nil {
			if ctx.Err() != nil {
				return res, ctx.Err()
			}
			partial = true
			res.ScanErrors++
			log.Warn("a folder could not be scanned: nothing will be deleted from this store in this run", "folder", f.Path, "error", err)
		}
	}
	changeOnly := map[string]bool{} // folders that were scanned for changes only: their unchanged items are not in current
	for _, fs := range scans {
		switch {
		case fs.ok && fs.full:
			res.FullFolders++
		case fs.ok:
			changeOnly[fs.folder.Path] = true
			res.ChangeFolders++
		}
		// A folder that could not be scanned is not listed here: its messages count as missing, which only matters for the
		// count of deletions that were held back (a failed scan holds back every deletion of the store).
	}

	// 2. compare with the index
	p := buildPlan(current, known, e.Opt.RetryFailed, func(folderPath string) bool { return !changeOnly[folderPath] })
	res.Unchanged = p.unchanged
	if e.Opt.SkipDuplicates {
		if st.Kind != "mailbox" {
			res.Duplicates = e.dropDuplicates(ctx, st, &p, known, log)
		}
		res.Duplicates += e.dropTwins(ctx, st, &p, known, log)
	}
	for id, k := range known {
		if _, seen := current[id]; !seen && changeOnly[k.FolderPath] {
			res.Unchanged++ // in a folder that was scanned for changes only, and did not change
		}
	}
	log.Info("scan finished", "folders", len(folders), "full_folders", res.FullFolders, "change_folders", res.ChangeFolders,
		"items", len(current), "stored", len(known),
		"new_or_changed", len(p.fetch), "updated", len(p.update), "senders", len(p.senders), "moved", len(p.move), "gone", len(p.remove),
		"duplicates", res.Duplicates)
	if e.Opt.DryRun {
		return res, nil
	}

	// 3. cheap changes first
	if err := chunks(p.move, 2000, func(c []model.MoveUpdate) error { return e.DB.Move(ctx, c) }); err != nil {
		return res, fmt.Errorf("store moved messages: %w", err)
	}
	res.Moved = len(p.move)
	if err := chunks(p.update, 2000, func(c []model.MetaUpdate) error { return e.DB.UpdateMeta(ctx, c) }); err != nil {
		return res, fmt.Errorf("update messages: %w", err)
	}
	res.Updated = len(p.update)
	if err := chunks(p.senders, 2000, func(c []model.SenderUpdate) error { return e.DB.UpdateSenders(ctx, c) }); err != nil {
		return res, fmt.Errorf("fill in the senders: %w", err)
	}
	res.SendersFilled = len(p.senders)

	// 4. read the text of what is new, newest first
	unread, err := e.fetchAll(ctx, st, p.fetch, known, &b.read, &res, log)
	if err != nil {
		return res, err
	}

	// 5. deletions last, behind the safeguards
	held := e.removeGone(ctx, p.remove, len(known), partial, &res, log)
	if ctx.Err() != nil {
		return res, ctx.Err()
	}

	// 6. remember how far this run saw, but only when it saw everything and applied everything: a watermark that
	// moved past an item that was not read, or a deletion that was held back, would hide it from the next run
	if e.Opt.Incremental && !partial && unread == 0 && !held {
		e.saveStates(ctx, st, scans, states, folders, scanStart, log)
	}

	// 7. the recipients of the messages that were indexed without them: they decide who may see a message, and reading
	// them is cheaper than saving files
	if err := e.readRecipients(ctx, st, &b.recipients, &res, log); err != nil {
		return res, err
	}

	// 8. the attachments of the messages that have none saved yet
	if err := e.saveAttachments(ctx, st, &b.attachments, &res, log); err != nil {
		return res, err
	}

	// 9. the layout and the pictures of the messages, and who they went to with names, which the page shows as the mail
	// looked in Outlook; last, because a mail is found and read as text without them
	if err := e.readContent(ctx, st, &b.content, &res, log); err != nil {
		return res, err
	}
	return res, nil
}

// dropDuplicates takes out of the plan the new items that the index holds already as a message of another store. A mail that
// was copied into a .pst is the same mail, one copy is enough, and reading the copy would cost what reading any mail costs
// (the first run over a large .pst of backups takes hours). It looks at items the index does not know and that were not
// found to be moved, never at one that is stored already, and it indexes the item when the question cannot be answered: a
// copy in the index is a nuisance (maillens dedupe removes it), a mail that is not there is a loss. It returns how many
// items it took out.
//
// It decides again in every complete scan of the folder, so that a copy is indexed when the mail it was left out for is
// gone from the other store.
func (e *Engine) dropDuplicates(ctx context.Context, st source.Store, p *plan, known map[string]model.Known, log *slog.Logger) int {
	var fresh []model.Meta
	for _, m := range p.fetch {
		if _, stored := known[m.EntryID]; !stored && m.InternetMessageID != "" && !m.ReceivedAt.IsZero() {
			fresh = append(fresh, m)
		}
	}
	if len(fresh) == 0 {
		return 0
	}
	held, err := e.DB.HeldElsewhere(ctx, st.Key, fresh)
	if err != nil {
		log.Warn("could not check whether the new items are copies of mail that another store holds: they are indexed", "error", err)
		return 0
	}
	if len(held) == 0 {
		return 0
	}
	kept := p.fetch[:0]
	n := 0
	for _, m := range p.fetch {
		if _, stored := known[m.EntryID]; !stored && held[m.EntryID] {
			n++
			continue
		}
		kept = append(kept, m)
	}
	p.fetch = kept
	return n
}

// scanOne scans one folder, completely or for changes. It leaves fs.ok false when the scan failed.
func (e *Engine) scanOne(ctx context.Context, fs *folderScan, indexed int, known map[string]model.Known, current map[string]model.Meta, scanStart time.Time, log *slog.Logger) error {
	f := fs.folder
	if e.Opt.Incremental && e.Opt.CheckCounts {
		if n, err := e.Src.Count(ctx, f); err == nil {
			fs.count = n
		} else {
			log.Debug("the item count of a folder is not available; its changes are not cross-checked", "folder", f.Path, "error", err)
		}
	}
	full, why := e.mustScanFully(fs, indexed, scanStart)
	if !full && e.Opt.CheckCounts && fs.count >= 0 && fs.prior.ItemCount < 0 {
		full, why = true, "no earlier item count"
	}

	if !full {
		since := e.changesSince(fs.prior.Watermark)
		newItems, err := e.readFolder(ctx, fs, source.ListOptions{ModifiedSince: since}, known, current)
		switch {
		case errors.Is(err, source.ErrNoFilter):
			full, why = true, "the source cannot scan by modification time"
		case err != nil:
			return err
		case e.Opt.CheckCounts && fs.count >= 0 && fs.prior.ItemCount >= 0 && fs.count-fs.prior.ItemCount != newItems:
			// More or fewer items than the new ones explain: something was deleted, moved, or arrived with an old
			// modification time (a mail that Outlook downloaded late), and only a complete scan tells what.
			full, why = true, fmt.Sprintf("the item count changed by %d and %d new items were found", fs.count-fs.prior.ItemCount, newItems)
		}
	}
	if full {
		log.Debug("scanning a folder completely", "folder", f.Path, "reason", why)
		fs.read, fs.maxMod = 0, time.Time{}
		if _, err := e.readFolder(ctx, fs, source.ListOptions{}, known, current); err != nil {
			return err
		}
	} else {
		log.Debug("scanned a folder for changes", "folder", f.Path, "since", e.changesSince(fs.prior.Watermark).Format(time.RFC3339), "items", fs.read)
	}
	fs.full, fs.ok = full, true
	return nil
}

// timeSlack is added to the overlap of a scan for changes. Outlook reports modification times in whole, rounded seconds
// but keeps more, so a time can be up to half a second later than the real one; an item modified in the same second as the
// watermark would be missed without it.
const timeSlack = 2 * time.Second

// changesSince is the time a scan for changes starts from: the watermark, less the overlap and the slack.
func (e *Engine) changesSince(watermark time.Time) time.Time {
	return watermark.Add(-e.Opt.WatermarkOverlap - timeSlack)
}

// mustScanFully says whether a folder has to be scanned completely in this run, and why.
func (e *Engine) mustScanFully(fs *folderScan, indexed int, now time.Time) (bool, string) {
	switch {
	case !e.Opt.Incremental:
		return true, "incremental scans are off"
	case e.Opt.Full:
		return true, "a complete scan was asked for"
	case e.Opt.RetryFailed || e.Opt.AllowMassDelete:
		return true, "the option needs every item"
	case !fs.hasPrior || fs.prior.Watermark.IsZero():
		return true, "no earlier scan"
	case fs.prior.ItemRule != ItemRule:
		return true, "the last complete scan was made by a version that reads other kinds of items"
	case e.Opt.FullScanEvery <= 0:
		return true, "full_scan_hours is 0"
	case now.Sub(fs.prior.LastFullAt) >= e.Opt.FullScanEvery:
		return true, "the last complete scan is old"
	case indexed != fs.prior.IndexedCount:
		return true, "the index holds other messages than the last run left"
	}
	return false, ""
}

// readFolder reads the rows of a folder into current and returns how many of them the index does not know.
func (e *Engine) readFolder(ctx context.Context, fs *folderScan, opt source.ListOptions, known map[string]model.Known, current map[string]model.Meta) (newItems int, err error) {
	err = e.Src.ListMeta(ctx, fs.folder, opt, func(m model.Meta) error {
		current[m.EntryID] = m
		fs.read++
		if m.ModifiedAt.After(fs.maxMod) {
			fs.maxMod = m.ModifiedAt
		}
		if _, ok := known[m.EntryID]; !ok {
			newItems++
		}
		return nil
	})
	return newItems, err
}

// saveStates remembers, for every folder that was scanned, how far the scan saw.
func (e *Engine) saveStates(ctx context.Context, st source.Store, scans []*folderScan, states map[string]model.ScanState, folders []source.Folder, scanStart time.Time, log *slog.Logger) {
	counts, err := e.DB.FolderCounts(ctx, st.Key)
	if err != nil {
		log.Warn("the scan states could not be saved: the next run scans completely", "error", err)
		return
	}
	var out []model.ScanState
	for _, fs := range scans {
		if !fs.ok {
			continue
		}
		s := model.ScanState{
			FolderPath: fs.folder.Path, Watermark: fs.prior.Watermark, ItemCount: fs.count,
			IndexedCount: counts[fs.folder.Path], LastFullAt: fs.prior.LastFullAt, ItemRule: fs.prior.ItemRule,
		}
		if fs.full {
			s.LastFullAt, s.ItemRule = scanStart, ItemRule
		}
		// the newest modification time seen, but never one in the future: a wrong clock would hide every later change
		if wm := fs.maxMod; !wm.IsZero() && wm.After(s.Watermark) {
			s.Watermark = minTime(wm, scanStart)
		}
		if s.Watermark.IsZero() {
			s.Watermark = scanStart // an empty folder: nothing was modified before this scan
		}
		out = append(out, s)
	}
	var forget []string
	if e.Opt.FolderFilter == "" {
		listed := make(map[string]bool, len(folders))
		for _, f := range folders {
			listed[f.Path] = true
		}
		for path := range states {
			if !listed[path] {
				forget = append(forget, path)
			}
		}
	}
	if err := e.DB.SaveScanStates(ctx, st.Key, out, forget); err != nil {
		log.Warn("the scan states could not be saved: the next run scans completely", "error", err)
	}
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// fetchAll reads the text of the items and stores them. It returns how many items it left unread because of the limit.
func (e *Engine) fetchAll(ctx context.Context, st source.Store, items []model.Meta, known map[string]model.Known, left *int, res *Result, log *slog.Logger) (unread int, err error) {
	if e.Opt.Limit > 0 {
		if len(items) > *left {
			log.Info("limit reached: only the newest messages are read in this run", "limit", e.Opt.Limit, "waiting", len(items)-*left)
			unread = len(items) - *left
			items = items[:*left]
		}
		*left -= len(items)
	}
	if len(items) == 0 {
		return unread, nil
	}
	batch := make([]model.Message, 0, e.batchSize())
	bytes := 0
	counted := make([]bool, 0, e.batchSize()) // true: replaced an existing message, false: a new one
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		if err := e.DB.Upsert(ctx, batch); err != nil {
			return fmt.Errorf("store messages: %w", err)
		}
		for _, replaced := range counted {
			if replaced {
				res.Updated++
			} else {
				res.Added++
			}
		}
		batch, counted, bytes = batch[:0], counted[:0], 0
		return nil
	}

	start := time.Now()
	lastLog := start
	for i, m := range items {
		if err := ctx.Err(); err != nil {
			_ = flush() // what was read is worth keeping
			return unread, err
		}
		msg := model.Message{StoreKey: st.Key, Meta: m}
		c, err := e.Src.Fetch(ctx, st.Key, m.EntryID, m.HasAttachments)
		switch {
		case err == nil:
			msg.Content = c
			msg.Body, msg.BodyTruncated = truncateRunes(c.Body, e.Opt.BodyMaxChars)
			// the scan cuts long values, the item has them whole
			msg.Subject = cmp.Or(c.FullSubject, m.Subject)
			msg.ToNames = cmp.Or(c.FullToNames, m.ToNames)
			msg.CcNames = cmp.Or(c.FullCcNames, m.CcNames)
		case errors.Is(err, source.ErrGone):
			res.Skipped++
			continue
		case ctx.Err() != nil:
			_ = flush()
			return unread, ctx.Err()
		default:
			// Keep what the scan knows, so that the message can still be found by its subject and is not read again
			// by accident on every run; "sync -retry-failed" reads it again.
			res.Failed++
			msg.FetchError = shorten(err.Error(), 300)
			log.Warn("an item could not be read; it is stored without its text", "folder", m.FolderPath, "error", err)
		}
		k, replaced := known[m.EntryID]
		if replaced && msg.SenderEmail == "" && k.SenderEmail != "" {
			// A sender that the index knows is not given up because the scan has none this time (Outlook did not say which
			// address the account has, or the address was filled in by "maillens fixsenders"): the people of the message
			// would lose it as well.
			msg.SenderEmail = k.SenderEmail
		}
		batch = append(batch, msg)
		counted = append(counted, replaced)
		bytes += len(msg.Body)
		if len(batch) >= e.batchSize() || bytes >= 8<<20 {
			if err := flush(); err != nil {
				return unread, err
			}
		}
		if time.Since(lastLog) >= 30*time.Second {
			done := i + 1
			rate := float64(done) / time.Since(start).Seconds()
			eta := time.Duration(float64(len(items)-done) / rate * float64(time.Second)).Round(time.Second)
			log.Info("progress", "read", done, "of", len(items), "per_second", fmt.Sprintf("%.1f", rate), "eta", eta)
			lastLog = time.Now()
		}
		if e.Opt.Pause > 0 {
			select {
			case <-time.After(e.Opt.Pause):
			case <-ctx.Done():
			}
		}
	}
	return unread, flush()
}

// removeGone deletes the stored messages whose item is gone, behind the safeguards. It returns true when a safeguard
// held deletions back (the setting that switches mirroring off is not a safeguard).
func (e *Engine) removeGone(ctx context.Context, ids []int64, stored int, partial bool, res *Result, log *slog.Logger) (held bool) {
	n := len(ids)
	if n == 0 {
		return false
	}
	switch {
	case !e.Opt.MirrorDeletions:
		log.Info("messages that are gone from Outlook stay in the index (mirror_deletions is off)", "count", n)
		res.DeletionsBlocked = n
		return false
	case partial:
		log.Warn("deletions skipped because the scan of this store was incomplete", "count", n)
		res.DeletionsBlocked = n
		return true
	case !e.Opt.AllowMassDelete && massDelete(n, stored, e.Opt.MassDeletePercent, e.Opt.MassDeleteMin):
		log.Error("refusing to remove this many messages from the index: a store or folder may be missing from Outlook; "+
			"if the removal is intended, run: maillens sync -allow-mass-delete",
			"count", n, "stored", stored, "percent", fmt.Sprintf("%.0f", float64(n)*100/float64(stored)))
		res.DeletionsBlocked = n
		return true
	}
	if err := chunks(ids, 5000, func(c []int64) error { return e.DB.Delete(ctx, c) }); err != nil {
		log.Error("messages could not be removed", "error", err)
		res.DeletionsBlocked = n
		return true
	}
	res.Deleted = n
	return false
}
