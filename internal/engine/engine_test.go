package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

// ---- fakes ----

type fakeAtt struct {
	source.Attachment
	data    []byte
	saveErr error
}

type listCall struct {
	folder string
	since  time.Time // zero for a complete scan
}

type fakeSource struct {
	stores     []source.Store
	folders    map[string][]source.Folder // by store key
	items      map[string][]model.Meta    // by folder path
	extra      map[string]int             // items of other kinds (meeting requests...) per folder: only Count sees them
	content    map[string]model.Content   // by entry id
	scanErr    map[string]error           // by folder path
	fetchErr   map[string]error           // by entry id
	foldersErr error                      // returned together with the folders
	fetched    []string

	noFilter bool  // a scan with ModifiedSince answers ErrNoFilter
	countErr error // Count fails
	scans    []listCall

	atts     map[string][]fakeAtt // the attachments of an item, by entry id
	attErr   map[string]error     // Attachments fails for the item
	attCalls []string

	rcpts     map[string]model.Recipients // the recipients of an item, by entry id; Fetch hands them over too
	rcptErr   map[string]error            // Recipients fails for the item
	rcptCalls []string                    // the items whose recipients were asked for by the recipients pass
	order     []string                    // "recipients:<entry>" and "attachments:<entry>" in the order they were asked for

	disp      map[string]fakeDisplay // what Display gives for an item, by entry id; an item that is not here is a plain text mail
	dispErr   map[string]error       // Display fails for the item
	dispCalls []string               // the items the content pass asked for

	cancelAfter     int // cancel the context after this many reads, 0 for never
	cancelAfterRcpt int // the same for the recipients pass
	cancelAfterDisp int // and for the content pass
	cancel          context.CancelFunc
}

func (f *fakeSource) Stores(context.Context) ([]source.Store, error) { return f.stores, nil }
func (f *fakeSource) Folders(_ context.Context, st source.Store) ([]source.Folder, error) {
	return f.folders[st.Key], f.foldersErr
}
func (f *fakeSource) ListMeta(_ context.Context, fo source.Folder, opt source.ListOptions, fn func(model.Meta) error) error {
	f.scans = append(f.scans, listCall{folder: fo.Path, since: opt.ModifiedSince})
	if !opt.ModifiedSince.IsZero() && f.noFilter {
		return source.ErrNoFilter
	}
	if err := f.scanErr[fo.Path]; err != nil {
		return err
	}
	for _, m := range f.items[fo.Path] {
		if !opt.ModifiedSince.IsZero() && !m.ModifiedAt.After(opt.ModifiedSince) {
			continue
		}
		if err := fn(m); err != nil {
			if errors.Is(err, source.ErrStop) {
				return nil
			}
			return err
		}
	}
	return nil
}
func (f *fakeSource) Count(_ context.Context, fo source.Folder) (int, error) {
	if f.countErr != nil {
		return 0, f.countErr
	}
	return len(f.items[fo.Path]) + f.extra[fo.Path], nil
}
func (f *fakeSource) Attachments(_ context.Context, _, entryID string, want func(source.Attachment) (string, bool)) ([]source.AttachmentOutcome, error) {
	f.attCalls = append(f.attCalls, entryID)
	f.order = append(f.order, "attachments:"+entryID)
	if err := f.attErr[entryID]; err != nil {
		return nil, err
	}
	var out []source.AttachmentOutcome
	for _, a := range f.atts[entryID] {
		o := source.AttachmentOutcome{Attachment: a.Attachment}
		if dest, ok := want(a.Attachment); ok {
			switch err := os.WriteFile(dest, a.data, 0o600); {
			case a.saveErr != nil:
				o.Err = a.saveErr
			case err != nil:
				o.Err = err
			default:
				o.Saved, o.Dest = true, dest
			}
		}
		out = append(out, o)
	}
	return out, nil
}
func (f *fakeSource) Fetch(_ context.Context, _, entryID string, _ bool) (model.Content, error) {
	f.fetched = append(f.fetched, entryID)
	if f.cancelAfter > 0 && len(f.fetched) >= f.cancelAfter {
		f.cancel()
	}
	if err := f.fetchErr[entryID]; err != nil {
		return model.Content{}, err
	}
	c := f.content[entryID]
	if rs, ok := f.rcpts[entryID]; ok { // reading an item reads its recipients too
		c.Recipients, c.BccNames, c.RecipientsRead = rs.List, rs.BccNames, true
	}
	return c, nil
}
func (f *fakeSource) Recipients(ctx context.Context, _, entryID string) (model.Recipients, error) {
	f.rcptCalls = append(f.rcptCalls, entryID)
	f.order = append(f.order, "recipients:"+entryID)
	if f.cancelAfterRcpt > 0 && len(f.rcptCalls) >= f.cancelAfterRcpt {
		f.cancel()
	}
	if err := f.rcptErr[entryID]; err != nil {
		return model.Recipients{}, err
	}
	rs, ok := f.rcpts[entryID]
	if !ok {
		return model.Recipients{}, nil // an item without recipients
	}
	return rs, nil
}

// fakeInline is a picture of a mail: how Outlook lists it and what is in it.
type fakeInline struct {
	source.InlineImage
	data    []byte
	saveErr error
}

// fakeDisplay is what Display answers for one item.
type fakeDisplay struct {
	format  int
	html    string
	rcpts   model.Recipients
	noRcpts bool // the recipients cannot be read
	inline  []fakeInline
}

func (f *fakeSource) Display(_ context.Context, _, entryID string, want func(source.InlineImage) (string, bool)) (source.Display, error) {
	f.dispCalls = append(f.dispCalls, entryID)
	f.order = append(f.order, "content:"+entryID)
	if f.cancelAfterDisp > 0 && len(f.dispCalls) >= f.cancelAfterDisp {
		f.cancel()
	}
	if err := f.dispErr[entryID]; err != nil {
		return source.Display{}, err
	}
	d := f.disp[entryID]
	out := source.Display{Format: d.format, HTML: d.html, Recipients: d.rcpts, RecipientsRead: !d.noRcpts}
	for _, in := range d.inline {
		o := source.InlineOutcome{InlineImage: in.InlineImage}
		if dest, ok := want(in.InlineImage); ok {
			switch err := os.WriteFile(dest, in.data, 0o600); {
			case in.saveErr != nil:
				o.Err = in.saveErr
			case err != nil:
				o.Err = err
			default:
				o.Saved, o.Dest = true, dest
			}
		}
		out.Inline = append(out.Inline, o)
	}
	return out, nil
}

func (f *fakeSource) Close() error { return nil }

type fakeRow struct {
	id      int64
	m       model.Message
	attDone bool                  // the attachments were looked at
	atts    []model.AttachmentRow // their records

	contentDone bool              // the layout, the pictures and the recipients to show were read
	html        string            // the HTML that was kept
	inline      []model.InlineRow // the pictures of the HTML
	shown       []model.Recipient // who the message went to, to show

	rcptDone bool     // the recipients were read (with the mail, or by the recipients pass)
	people   []string // who the message is about
	bccAddrs []string
	bccNames string
}

type fakeDB struct {
	rows    map[string]*fakeRow // storeKey|entryID
	nextID  int64
	runs    []model.RunRecord
	held    bool
	states  map[string]model.ScanState // storeKey|folder path
	mailbox string                     // the bound mailbox
	saves   int                        // how often scan states were saved

	rcptSaves   int   // how often the recipients of a message were saved by the recipients pass
	rcptSaveErr error // SaveRecipients fails with this

	contentSaves   int   // how often the content of a message was saved
	contentSaveErr error // SaveContent fails with this

	heldCalls int   // how often HeldElsewhere was asked
	heldErr   error // HeldElsewhere fails with this

	twinCalls int   // how often HeldAsTwin was asked
	twinErr   error // HeldAsTwin fails with this

	senderUpdates int   // how many messages UpdateSenders was asked to fill in
	senderErr     error // UpdateSenders fails with this
}

func newFakeDB() *fakeDB {
	return &fakeDB{rows: map[string]*fakeRow{}, nextID: 1, states: map[string]model.ScanState{}}
}

func (d *fakeDB) BindMailbox(_ context.Context, key string, bind bool) error {
	if d.mailbox != "" {
		if d.mailbox != key {
			return &store.MailboxMismatch{Bound: d.mailbox, Got: key}
		}
		return nil
	}
	for _, r := range d.rows {
		if strings.HasPrefix(r.m.StoreKey, "mailbox:") && r.m.StoreKey != key {
			return &store.MailboxMismatch{Bound: r.m.StoreKey, Got: key}
		}
	}
	if bind {
		d.mailbox = key
	}
	return nil
}

func (d *fakeDB) FolderCounts(_ context.Context, storeKey string) (map[string]int, error) {
	out := map[string]int{}
	for _, r := range d.rows {
		if r.m.StoreKey == storeKey {
			out[r.m.FolderPath]++
		}
	}
	return out, nil
}

func (d *fakeDB) ScanStates(_ context.Context, storeKey string) (map[string]model.ScanState, error) {
	out := map[string]model.ScanState{}
	for k, s := range d.states {
		if strings.HasPrefix(k, storeKey+"|") {
			out[s.FolderPath] = s
		}
	}
	return out, nil
}

func (d *fakeDB) SaveScanStates(_ context.Context, storeKey string, states []model.ScanState, forget []string) error {
	d.saves++
	for _, s := range states {
		d.states[rowKey(storeKey, s.FolderPath)] = s
	}
	for _, p := range forget {
		delete(d.states, rowKey(storeKey, p))
	}
	return nil
}

func (d *fakeDB) PendingAttachments(_ context.Context, storeKey string, retry bool) ([]model.PendingMessage, error) {
	var rows []*fakeRow
	for _, r := range d.rows {
		if retry && r.attDone {
			for _, a := range r.atts {
				if a.State == model.AttError {
					r.attDone = false
				}
			}
		}
		if r.m.StoreKey == storeKey && r.m.HasAttachments && !r.attDone && r.m.FetchError == "" {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].m.ReceivedAt.Equal(rows[j].m.ReceivedAt) {
			return rows[i].m.ReceivedAt.After(rows[j].m.ReceivedAt)
		}
		return rows[i].id > rows[j].id
	})
	out := make([]model.PendingMessage, len(rows))
	for i, r := range rows {
		out[i] = model.PendingMessage{ID: r.id, EntryID: r.m.EntryID}
	}
	return out, nil
}

func (d *fakeDB) PendingRecipients(_ context.Context, storeKey string) ([]model.PendingMessage, error) {
	var rows []*fakeRow
	for _, r := range d.rows {
		if r.m.StoreKey == storeKey && !r.rcptDone && r.m.FetchError == "" {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].m.ReceivedAt.Equal(rows[j].m.ReceivedAt) {
			return rows[i].m.ReceivedAt.After(rows[j].m.ReceivedAt)
		}
		return rows[i].id > rows[j].id
	})
	out := make([]model.PendingMessage, len(rows))
	for i, r := range rows {
		out[i] = model.PendingMessage{ID: r.id, EntryID: r.m.EntryID, SenderEmail: r.m.SenderEmail}
	}
	return out, nil
}

func (d *fakeDB) SaveRecipients(_ context.Context, id int64, u model.RecipientsUpdate) error {
	if d.rcptSaveErr != nil {
		return d.rcptSaveErr
	}
	r := d.byID(id)
	if r == nil {
		return store.ErrNotFound
	}
	r.rcptDone, r.people, r.bccAddrs, r.bccNames = true, u.People, u.BccAddrs, u.BccNames
	d.rcptSaves++
	return nil
}

func (d *fakeDB) PendingContent(_ context.Context, storeKey string, retry bool) ([]model.PendingMessage, error) {
	var rows []*fakeRow
	for _, r := range d.rows {
		if retry && r.contentDone {
			for _, in := range r.inline {
				if in.State == model.AttError {
					r.contentDone = false
				}
			}
		}
		if r.m.StoreKey == storeKey && !r.contentDone && r.m.FetchError == "" {
			rows = append(rows, r)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].m.ReceivedAt.Equal(rows[j].m.ReceivedAt) {
			return rows[i].m.ReceivedAt.After(rows[j].m.ReceivedAt)
		}
		return rows[i].id > rows[j].id
	})
	out := make([]model.PendingMessage, len(rows))
	for i, r := range rows {
		out[i] = model.PendingMessage{ID: r.id, EntryID: r.m.EntryID, SenderEmail: r.m.SenderEmail}
	}
	return out, nil
}

func (d *fakeDB) SaveContent(_ context.Context, id int64, u model.ContentUpdate) error {
	if d.contentSaveErr != nil {
		return d.contentSaveErr
	}
	r := d.byID(id)
	if r == nil {
		return store.ErrNotFound
	}
	r.contentDone, r.html, r.inline = true, u.HTML, u.Inline
	if u.RecipientsRead {
		r.shown = u.Recipients
	}
	d.contentSaves++
	return nil
}

func (d *fakeDB) SaveAttachments(_ context.Context, id int64, rows []model.AttachmentRow) error {
	r := d.byID(id)
	if r == nil {
		return store.ErrNotFound
	}
	r.attDone, r.atts = true, rows
	return nil
}

func rowKey(storeKey, entry string) string { return storeKey + "|" + entry }

func (d *fakeDB) Lock(context.Context) (func(), error) {
	if d.held {
		return nil, store.ErrLocked
	}
	d.held = true
	return func() { d.held = false }, nil
}
func (d *fakeDB) Known(_ context.Context, storeKey string) (map[string]model.Known, error) {
	out := map[string]model.Known{}
	for _, r := range d.rows {
		if r.m.StoreKey == storeKey {
			out[r.m.EntryID] = model.Known{ID: r.id, FolderPath: r.m.FolderPath, InternetMessageID: r.m.InternetMessageID,
				SizeBytes: r.m.SizeBytes, ReceivedAt: r.m.ReceivedAt, ModifiedAt: r.m.ModifiedAt, FetchFailed: r.m.FetchError != "", Unread: r.m.Unread,
				SenderEmail: r.m.SenderEmail}
		}
	}
	return out, nil
}
func (d *fakeDB) Upsert(_ context.Context, msgs []model.Message) error {
	for _, m := range msgs {
		k := rowKey(m.StoreKey, m.EntryID)
		if r, ok := d.rows[k]; ok {
			// the rule of the real table: the attachments are saved again only when they can have changed
			sizeMoved := r.m.SizeBytes - m.SizeBytes
			if sizeMoved < 0 {
				sizeMoved = -sizeMoved
			}
			if r.m.HasAttachments != m.HasAttachments || r.m.AttachmentNames != m.AttachmentNames || sizeMoved > 8192 {
				r.attDone = false
			}
			if r.m.Body != m.Body { // the rule of the real table: the content is read again when the text changed
				r.contentDone = false
			}
			r.m = m
			if m.RecipientsRead { // the recipients of the last good read are the truth
				r.rcptDone, r.people, r.bccAddrs, r.bccNames = true, m.People(), model.AddressesOf(m.SenderEmail, m.Recipients).Bcc, m.BccNames
			} else {
				// a failed read keeps what is known, adds the sender the message has now and waits for the pass again
				r.rcptDone = false
				for _, p := range m.People() {
					if !slices.Contains(r.people, p) {
						r.people = append(r.people, p)
					}
				}
			}
		} else {
			row := &fakeRow{id: d.nextID, m: m, people: m.People()}
			if m.RecipientsRead {
				row.rcptDone, row.bccAddrs, row.bccNames = true, model.AddressesOf(m.SenderEmail, m.Recipients).Bcc, m.BccNames
			}
			d.rows[k] = row
			d.nextID++
		}
	}
	return nil
}
func (d *fakeDB) byID(id int64) *fakeRow {
	for _, r := range d.rows {
		if r.id == id {
			return r
		}
	}
	return nil
}
func (d *fakeDB) UpdateMeta(_ context.Context, ups []model.MetaUpdate) error {
	for _, u := range ups {
		r := d.byID(u.ID)
		if r == nil {
			return fmt.Errorf("no row %d", u.ID)
		}
		r.m.FolderPath, r.m.ModifiedAt, r.m.Importance, r.m.Unread = u.FolderPath, u.ModifiedAt, u.Importance, u.Unread
	}
	return nil
}
func (d *fakeDB) UpdateSenders(_ context.Context, ups []model.SenderUpdate) error {
	if d.senderErr != nil {
		return d.senderErr
	}
	d.senderUpdates += len(ups)
	for _, u := range ups {
		r := d.byID(u.ID)
		if r == nil {
			return fmt.Errorf("no row %d", u.ID)
		}
		if r.m.SenderEmail != "" { // the rule of the real table: a sender that is known is never replaced
			continue
		}
		r.m.SenderEmail = u.Email
		for _, p := range model.AddressesOf(u.Email, nil).People {
			if !slices.Contains(r.people, p) {
				r.people = append(r.people, p)
			}
		}
	}
	return nil
}
func (d *fakeDB) Move(_ context.Context, mvs []model.MoveUpdate) error {
	for _, mv := range mvs {
		r := d.byID(mv.ID)
		if r == nil {
			return fmt.Errorf("no row %d", mv.ID)
		}
		delete(d.rows, rowKey(r.m.StoreKey, r.m.EntryID))
		r.m.EntryID, r.m.FolderPath, r.m.ModifiedAt, r.m.SizeBytes = mv.EntryID, mv.FolderPath, mv.ModifiedAt, mv.SizeBytes
		d.rows[rowKey(r.m.StoreKey, r.m.EntryID)] = r
	}
	return nil
}
func (d *fakeDB) Delete(_ context.Context, ids []int64) error {
	for _, id := range ids {
		if r := d.byID(id); r != nil {
			delete(d.rows, rowKey(r.m.StoreKey, r.m.EntryID))
		}
	}
	return nil
}
func (d *fakeDB) RecordRun(_ context.Context, r model.RunRecord) error {
	d.runs = append(d.runs, r)
	return nil
}

var _ source.Source = (*fakeSource)(nil)
var _ store.Writer = (*fakeDB)(nil)

// ---- a small world ----

const mailbox = "mailbox:me"

func day(n int) time.Time { return time.Date(2026, 11, n, 12, 0, 0, 0, time.UTC) }

type world struct {
	src    *fakeSource
	db     *fakeDB
	clock  time.Time    // the time of the run; zero for the real clock
	attach *Attachments // nil: attachments are not saved
}

func newWorld() *world {
	st := source.Store{Key: mailbox, Kind: "mailbox", DisplayName: "me"}
	return &world{
		src: &fakeSource{
			stores: []source.Store{st}, folders: map[string][]source.Folder{}, items: map[string][]model.Meta{},
			content: map[string]model.Content{}, scanErr: map[string]error{}, fetchErr: map[string]error{},
			extra: map[string]int{}, atts: map[string][]fakeAtt{}, attErr: map[string]error{},
			rcpts: map[string]model.Recipients{}, rcptErr: map[string]error{},
			disp: map[string]fakeDisplay{}, dispErr: map[string]error{},
		},
		db: newFakeDB(),
	}
}

func (w *world) folder(path string) { w.folderIn(mailbox, path) }
func (w *world) folderIn(storeKey, path string) {
	w.src.folders[storeKey] = append(w.src.folders[storeKey], source.Folder{StoreKey: storeKey, Path: path, EntryID: "F:" + path})
}

func (w *world) add(folder, entry, msgID string, size int64, received time.Time, body string) {
	w.src.items[folder] = append(w.src.items[folder], model.Meta{
		EntryID: entry, FolderPath: folder, InternetMessageID: msgID, Subject: "subject " + entry,
		SizeBytes: size, ReceivedAt: received, ModifiedAt: received, Importance: 1,
	})
	w.src.content[entry] = model.Content{Body: body}
}

func (w *world) remove(folder, entry string) {
	var keep []model.Meta
	for _, m := range w.src.items[folder] {
		if m.EntryID != entry {
			keep = append(keep, m)
		}
	}
	w.src.items[folder] = keep
}

func (w *world) edit(folder, entry string, fn func(*model.Meta)) {
	for i := range w.src.items[folder] {
		if w.src.items[folder][i].EntryID == entry {
			fn(&w.src.items[folder][i])
		}
	}
}

func opts() Options {
	return Options{MirrorDeletions: true, MassDeletePercent: 50, MassDeleteMin: 10, BodyMaxChars: 1000, BatchSize: 2}
}

func (w *world) run(o Options) (Result, error) {
	e := &Engine{Src: w.src, DB: w.db, Opt: o, Attach: w.attach}
	if !w.clock.IsZero() {
		e.Now = func() time.Time { return w.clock }
	}
	return e.Run(context.Background())
}

func (w *world) mustRun(t *testing.T, o Options) Result {
	t.Helper()
	r, err := w.run(o)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	return r
}

func (w *world) row(entry string) *fakeRow { return w.db.rows[rowKey(mailbox, entry)] }

func standard() *world {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.folder(`me\Sent`)
	w.add(`me\Inbox`, "e1", "<1>", 100, day(1), "one")
	w.add(`me\Sent`, "e3", "<3>", 300, day(3), "three")
	w.add(`me\Inbox`, "e2", "<2>", 200, day(2), "two")
	return w
}

// ---- tests ----

func TestFirstRunStoresEverythingNewestFirstAndTheSecondRunReadsNothing(t *testing.T) {
	w := standard()
	r := w.mustRun(t, opts())
	if r.Added != 3 || r.Updated != 0 || r.Failed != 0 || r.Deleted != 0 {
		t.Errorf("first run: %+v", r)
	}
	if got := strings.Join(w.src.fetched, ","); got != "e3,e2,e1" {
		t.Errorf("the newest mail is read first, got %s", got)
	}
	if len(w.db.rows) != 3 || w.row("e2").m.Body != "two" || w.row("e2").m.StoreKey != mailbox {
		t.Errorf("rows: %d", len(w.db.rows))
	}
	if len(w.db.runs) != 1 || w.db.runs[0].Added != 3 || w.db.runs[0].Kind != "sync" {
		t.Errorf("the run is recorded: %+v", w.db.runs)
	}

	w.src.fetched = nil
	r = w.mustRun(t, opts())
	if r.Added+r.Updated+r.Moved+r.Deleted != 0 || r.Unchanged != 3 || len(w.src.fetched) != 0 {
		t.Errorf("an unchanged mailbox changes nothing and reads nothing: %+v fetched=%v", r, w.src.fetched)
	}
}

func TestTheValuesOfTheItemReplaceTheOnesTheScanCut(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.add(`me\Inbox`, "e1", "<1>", 100, day(1), "one")
	w.add(`me\Inbox`, "e2", "<2>", 200, day(2), "two")
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.ToNames, m.CcNames = "Ann; Bo", "Cy; Di" })
	w.edit(`me\Inbox`, "e2", func(m *model.Meta) { m.ToNames = "Ann" })
	w.src.content["e1"] = model.Content{Body: "one", FullSubject: "the whole subject", FullToNames: "Ann; Bob", FullCcNames: "Cy; Dina"}
	w.mustRun(t, opts())

	if m := w.row("e1").m; m.Subject != "the whole subject" || m.ToNames != "Ann; Bob" || m.CcNames != "Cy; Dina" {
		t.Errorf("the item has the whole values: %q %q %q", m.Subject, m.ToNames, m.CcNames)
	}
	if m := w.row("e2").m; m.Subject != "subject e2" || m.ToNames != "Ann" {
		t.Errorf("without a value from the item the scan's stands: %q %q", m.Subject, m.ToNames)
	}
}

func TestReadingAMailDoesNotMakeItBeReadAgain(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.src.fetched = nil
	// Outlook moves the modification time and may change the importance when a mail is read or flagged
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.ModifiedAt = day(10); m.Importance = 2 })
	r := w.mustRun(t, opts())
	if r.Updated != 1 || r.Added != 0 || len(w.src.fetched) != 0 {
		t.Errorf("a metadata change is an update without a read: %+v fetched=%v", r, w.src.fetched)
	}
	if got := w.row("e1").m; !got.ModifiedAt.Equal(day(10)) || got.Importance != 2 || got.Body != "one" {
		t.Errorf("row after update: %+v", got)
	}
}

func TestAChangedSizeIsReadAgain(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.src.fetched = nil
	w.edit(`me\Inbox`, "e1", func(m *model.Meta) { m.SizeBytes = 150 })
	w.src.content["e1"] = model.Content{Body: "one, edited"}
	r := w.mustRun(t, opts())
	if r.Updated != 1 || r.Added != 0 || strings.Join(w.src.fetched, ",") != "e1" || w.row("e1").m.Body != "one, edited" {
		t.Errorf("%+v fetched=%v body=%q", r, w.src.fetched, w.row("e1").m.Body)
	}
}

func TestAMovedMailIsFollowedNotReadAgain(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	idBefore := w.row("e2").id
	w.src.fetched = nil
	// moving an item to another folder gives it a new entry id; the Message-ID and the size stay
	w.remove(`me\Inbox`, "e2")
	w.add(`me\Sent`, "e2-moved", "<2>", 200, day(2), "two")
	r := w.mustRun(t, opts())
	if r.Moved != 1 || r.Deleted != 0 || r.Added != 0 || len(w.src.fetched) != 0 {
		t.Errorf("a move is not a delete and a new mail: %+v fetched=%v", r, w.src.fetched)
	}
	if w.row("e2") != nil || w.row("e2-moved") == nil || w.row("e2-moved").id != idBefore || w.row("e2-moved").m.FolderPath != `me\Sent` {
		t.Errorf("the stored message follows the item")
	}
}

func TestDeletionsAreMirrored(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.remove(`me\Inbox`, "e1")
	r := w.mustRun(t, opts())
	if r.Deleted != 1 || len(w.db.rows) != 2 || w.row("e1") != nil {
		t.Errorf("%+v rows=%d", r, len(w.db.rows))
	}
}

func TestMirroringCanBeSwitchedOff(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.remove(`me\Inbox`, "e1")
	o := opts()
	o.MirrorDeletions = false
	r := w.mustRun(t, o)
	if r.Deleted != 0 || r.DeletionsBlocked != 1 || w.row("e1") == nil {
		t.Errorf("%+v", r)
	}
}

func TestAMassDeletionIsRefusedUnlessAllowed(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	for i := 0; i < 20; i++ {
		w.add(`me\Inbox`, fmt.Sprintf("e%02d", i), fmt.Sprintf("<%d>", i), int64(100+i), day(1).Add(time.Duration(i)*time.Minute), "text")
	}
	w.mustRun(t, opts())

	// a clean up of one mail is fine
	w.remove(`me\Inbox`, "e00")
	if r := w.mustRun(t, opts()); r.Deleted != 1 {
		t.Errorf("a small deletion goes through: %+v", r)
	}

	// 14 of the remaining 19 vanish: a store went missing, not a clean up
	for i := 1; i < 15; i++ {
		w.remove(`me\Inbox`, fmt.Sprintf("e%02d", i))
	}
	r := w.mustRun(t, opts())
	if r.Deleted != 0 || r.DeletionsBlocked != 14 || len(w.db.rows) != 19 {
		t.Errorf("a mass deletion is refused: %+v rows=%d", r, len(w.db.rows))
	}
	o := opts()
	o.AllowMassDelete = true
	r = w.mustRun(t, o)
	if r.Deleted != 14 || len(w.db.rows) != 5 {
		t.Errorf("with the override it goes through: %+v rows=%d", r, len(w.db.rows))
	}
}

func TestAFolderThatCannotBeScannedBlocksAllDeletionsButNotTheRest(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.src.scanErr[`me\Sent`] = errors.New("the folder is damaged")
	w.remove(`me\Inbox`, "e1")
	w.add(`me\Inbox`, "e4", "<4>", 400, day(4), "four")
	r, err := w.run(opts())
	if err != nil {
		t.Fatalf("a damaged folder does not fail the run: %v", err)
	}
	if r.Deleted != 0 || r.ScanErrors != 1 || r.DeletionsBlocked != 2 {
		t.Errorf("nothing may be deleted when part of the mailbox could not be seen: %+v", r)
	}
	if w.row("e3") == nil || w.row("e1") == nil {
		t.Error("the mails of the damaged folder must survive")
	}
	if w.row("e4") == nil || r.Added != 1 {
		t.Error("new mail in the healthy folder is still stored")
	}
	if w.db.runs[len(w.db.runs)-1].Note == "" {
		t.Error("the run record says that the scan was incomplete")
	}
}

func TestAnIncompleteFolderListBlocksDeletions(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.src.foldersErr = fmt.Errorf("%w: a folder could not be read", source.ErrPartial)
	w.remove(`me\Inbox`, "e1")
	r := w.mustRun(t, opts())
	if r.Deleted != 0 || r.DeletionsBlocked != 1 || r.ScanErrors != 1 {
		t.Errorf("%+v", r)
	}
}

func TestAnUnreadableItemIsStoredWithoutTextAndNotReadAgainUnlessAsked(t *testing.T) {
	w := standard()
	w.src.fetchErr["e2"] = errors.New("the item is corrupt")
	r := w.mustRun(t, opts())
	if r.Added != 3 || r.Failed != 1 {
		t.Errorf("%+v", r)
	}
	if got := w.row("e2").m; got.FetchError == "" || got.Body != "" || got.Subject != "subject e2" {
		t.Errorf("stored with what the scan knows: %+v", got)
	}

	w.src.fetched = nil
	if r := w.mustRun(t, opts()); r.Failed != 0 || len(w.src.fetched) != 0 {
		t.Errorf("a failed item is not read again by accident: %+v fetched=%v", r, w.src.fetched)
	}

	delete(w.src.fetchErr, "e2")
	o := opts()
	o.RetryFailed = true
	r = w.mustRun(t, o)
	if r.Updated != 1 || strings.Join(w.src.fetched, ",") != "e2" || w.row("e2").m.FetchError != "" || w.row("e2").m.Body != "two" {
		t.Errorf("-retry-failed reads it again: %+v fetched=%v", r, w.src.fetched)
	}
}

func TestAnItemThatVanishedBetweenScanAndReadIsSkipped(t *testing.T) {
	w := standard()
	w.src.fetchErr["e1"] = fmt.Errorf("gone: %w", source.ErrGone)
	r := w.mustRun(t, opts())
	if r.Skipped != 1 || r.Failed != 0 || r.Added != 2 || w.row("e1") != nil {
		t.Errorf("%+v", r)
	}
}

func TestALimitMakesARunPartialAndTheNextRunContinues(t *testing.T) {
	w := standard()
	o := opts()
	o.Limit = 2
	r := w.mustRun(t, o)
	if r.Added != 2 || strings.Join(w.src.fetched, ",") != "e3,e2" || len(w.db.rows) != 2 {
		t.Errorf("only the newest two: %+v fetched=%v", r, w.src.fetched)
	}
	w.src.fetched = nil
	r = w.mustRun(t, opts())
	if r.Added != 1 || strings.Join(w.src.fetched, ",") != "e1" || len(w.db.rows) != 3 {
		t.Errorf("the next run carries on where the last stopped: %+v fetched=%v", r, w.src.fetched)
	}
}

func TestALimitCountsForTheWholeRunAndTheMailboxComesFirst(t *testing.T) {
	w := newWorld()
	pst := source.Store{Key: `pst:d:\mail\old.pst`, Kind: "pst", DisplayName: "Old"}
	w.src.stores = append([]source.Store{pst}, w.src.stores...) // Outlook may list a data file before the mailbox
	w.folder(`me\Inbox`)
	w.folderIn(pst.Key, `Old\Inbox`)
	w.add(`Old\Inbox`, "p1", "<p1>", 10, day(9), "from the data file")
	w.add(`Old\Inbox`, "p2", "<p2>", 20, day(8), "also from the data file")
	w.add(`me\Inbox`, "e1", "<1>", 100, day(1), "one")
	w.add(`me\Inbox`, "e2", "<2>", 200, day(2), "two")
	o := opts()
	o.Limit = 3
	r := w.mustRun(t, o)
	if r.Added != 3 || strings.Join(w.src.fetched, ",") != "e2,e1,p1" {
		t.Errorf("the mailbox first and three messages in all: %+v fetched=%v", r, w.src.fetched)
	}
}

func TestAFolderFilterLeavesTheOtherFoldersAlone(t *testing.T) {
	w := standard()
	w.mustRun(t, opts())
	w.src.fetched = nil
	w.remove(`me\Inbox`, "e1")                          // gone from a folder outside the filter
	w.add(`me\Inbox`, "e5", "<5>", 500, day(5), "five") // new in a folder outside the filter
	w.add(`me\Sent`, "e6", "<6>", 600, day(6), "six")   // new in the filtered folder
	o := opts()
	o.FolderFilter = "sent"
	r := w.mustRun(t, o)
	if r.Added != 1 || r.Deleted != 0 || w.row("e6") == nil || w.row("e5") != nil || w.row("e1") == nil {
		t.Errorf("only the filtered folder is looked at: %+v", r)
	}
}

func TestAStoreFilterSelectsStores(t *testing.T) {
	w := standard()
	w.src.stores = append(w.src.stores, source.Store{Key: `pst:d:\mail\old.pst`, Kind: "pst", DisplayName: "Old"})
	w.folderIn(`pst:d:\mail\old.pst`, `Old\Inbox`)
	w.add(`Old\Inbox`, "p1", "<p1>", 50, day(1), "old mail")
	o := opts()
	o.StoreFilter = "pst"
	r := w.mustRun(t, o)
	if r.Added != 1 || len(w.db.rows) != 1 {
		t.Errorf("only the pst: %+v rows=%d", r, len(w.db.rows))
	}
	if _, err := w.run(Options{StoreFilter: "nothing-matches", BatchSize: 1, BodyMaxChars: 100}); err == nil {
		t.Error("a filter that matches no store is an error, not a silent success")
	}
}

func TestADryRunChangesNothing(t *testing.T) {
	w := standard()
	o := opts()
	o.DryRun = true
	r := w.mustRun(t, o)
	if len(w.db.rows) != 0 || len(w.src.fetched) != 0 || len(w.db.runs) != 0 || r.Added != 0 {
		t.Errorf("dry run wrote or read: rows=%d fetched=%v runs=%d %+v", len(w.db.rows), w.src.fetched, len(w.db.runs), r)
	}
}

func TestALongBodyIsCutAtACharacterBoundary(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.add(`me\Inbox`, "e1", "<1>", 100, day(1), "héllo wörld, ünïcode")
	o := opts()
	o.BodyMaxChars = 5
	w.mustRun(t, o)
	got := w.row("e1").m
	if got.Body != "héllo" || !got.BodyTruncated || !utf8.ValidString(got.Body) {
		t.Errorf("body %q truncated=%v", got.Body, got.BodyTruncated)
	}
}

func TestAnInterruptedRunKeepsWhatWasRead(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	for i := 1; i <= 5; i++ {
		w.add(`me\Inbox`, fmt.Sprintf("e%d", i), fmt.Sprintf("<%d>", i), int64(i), day(i), "text")
	}
	ctx, cancel := context.WithCancel(context.Background())
	w.src.cancel, w.src.cancelAfter = cancel, 2
	o := opts()
	o.BatchSize = 10 // the two messages are still in the batch when the run is interrupted
	e := &Engine{Src: w.src, DB: w.db, Opt: o}
	r, err := e.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("an interrupted run reports it: %v", err)
	}
	if len(w.db.rows) != 2 || r.Added != 2 {
		t.Errorf("what was read before the interruption is stored: rows=%d %+v", len(w.db.rows), r)
	}
	if len(w.db.runs) != 1 {
		t.Errorf("the run is recorded even though the context ended: %d", len(w.db.runs))
	}
	// and the next run finishes the job
	w.src.cancelAfter = 0
	w.src.fetched = nil
	if r := w.mustRun(t, opts()); r.Added != 3 || len(w.db.rows) != 5 {
		t.Errorf("resumed: %+v rows=%d", r, len(w.db.rows))
	}
}

func TestNoStoreIsAnError(t *testing.T) {
	w := newWorld()
	w.src.stores = nil
	if _, err := w.run(opts()); err == nil || !strings.Contains(err.Error(), "no store to index") {
		t.Errorf("got %v", err)
	}
}

// ---- the plan on its own ----

func TestPlanMovesAsManyItemsAsThereAreStoredCandidates(t *testing.T) {
	k := func(id int64, d int) model.Known {
		return model.Known{ID: id, InternetMessageID: "<x>", SizeBytes: 10, ReceivedAt: day(d)}
	}
	known := map[string]model.Known{"old5": k(5, 3), "old6": k(6, 2), "old7": {ID: 7, InternetMessageID: "", SizeBytes: 10}}
	cur := func(entry string, d int) model.Meta {
		return model.Meta{EntryID: entry, InternetMessageID: "<x>", SizeBytes: 10, ReceivedAt: day(d), FolderPath: "f"}
	}
	current := map[string]model.Meta{"n1": cur("n1", 3), "n2": cur("n2", 2), "n3": cur("n3", 1)}
	p := buildPlan(current, known, false, nil)
	if len(p.move) != 2 || p.move[0].ID != 5 || p.move[1].ID != 6 {
		t.Errorf("two stored candidates, two moves: %+v", p.move)
	}
	if len(p.fetch) != 1 || p.fetch[0].EntryID != "n3" {
		t.Errorf("the third new item is read (the older one): %+v", p.fetch)
	}
	if len(p.remove) != 1 || p.remove[0] != 7 {
		t.Errorf("a stored message without a Message-ID cannot be matched and is gone: %v", p.remove)
	}
}

func TestMassDelete(t *testing.T) {
	cases := []struct {
		n, total, pct, min int
		want               bool
	}{
		{1, 20, 10, 0, false},    // 5% of the index: below the 10% threshold
		{15, 20, 50, 10, true},   // 75% and more than 10 messages
		{5, 20, 50, 10, false},   // under the minimum count
		{12, 100, 50, 10, false}, // under the percentage
		{0, 0, 10, 0, false},
		{2000, 100000, 10, 1000, false}, // a real clean up of 2%
		{20000, 100000, 10, 1000, true}, // 20%
	}
	for _, c := range cases {
		if got := massDelete(c.n, c.total, c.pct, c.min); got != c.want {
			t.Errorf("massDelete(%d of %d, %d%%, min %d) = %v, want %v", c.n, c.total, c.pct, c.min, got, c.want)
		}
	}
}

func TestTruncateRunes(t *testing.T) {
	if s, cut := truncateRunes("abc", 5); s != "abc" || cut {
		t.Error("short")
	}
	if s, cut := truncateRunes("abcdef", 3); s != "abc" || !cut {
		t.Error("ascii")
	}
	if s, cut := truncateRunes("日本語です", 3); s != "日本語" || !cut {
		t.Errorf("multi-byte: %q", s)
	}
	if s, cut := truncateRunes("日本語", 3); s != "日本語" || cut {
		t.Errorf("exactly max characters is not cut: %q %v", s, cut)
	}
	if s, cut := truncateRunes("abc", 0); s != "abc" || cut {
		t.Error("no limit")
	}
}

func TestAMovedMailIsFollowedEvenWhenTheMoveChangedItsSize(t *testing.T) {
	// found with a real Outlook: a move gives the item a new entry id and a few hundred bytes more
	w := standard()
	w.mustRun(t, opts())
	idBefore := w.row("e2").id
	w.src.fetched = nil
	w.remove(`me\Inbox`, "e2")
	w.add(`me\Sent`, "e2-moved", "<2>", 572, day(2), "two")
	r := w.mustRun(t, opts())
	if r.Moved != 1 || r.Added != 0 || r.Deleted != 0 || len(w.src.fetched) != 0 {
		t.Errorf("the Message-ID and the time of delivery identify the item: %+v fetched=%v", r, w.src.fetched)
	}
	if w.row("e2-moved") == nil || w.row("e2-moved").id != idBefore || w.row("e2-moved").m.SizeBytes != 572 {
		t.Error("the stored message follows the item and takes its new size")
	}
}

func TestWithoutATimeOfDeliveryAMoveNeedsTheSameSize(t *testing.T) {
	w := newWorld()
	w.folder(`me\Inbox`)
	w.folder(`me\Sent`)
	w.add(`me\Inbox`, "e1", "<1>", 100, time.Time{}, "one")
	w.add(`me\Inbox`, "e2", "<2>", 200, time.Time{}, "two")
	w.mustRun(t, opts())
	w.src.fetched = nil

	w.remove(`me\Inbox`, "e1")
	w.add(`me\Sent`, "e1-moved", "<1>", 100, time.Time{}, "one")
	w.remove(`me\Inbox`, "e2")
	w.add(`me\Sent`, "e2-moved", "<2>", 260, time.Time{}, "two")
	r := w.mustRun(t, opts())
	if r.Moved != 1 || r.Added != 1 || r.Deleted != 1 {
		t.Errorf("the one with the same size is a move, the other cannot be told from a new mail: %+v", r)
	}
}
