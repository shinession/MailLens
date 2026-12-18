package pg

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

// multiMinVersion is the schema version of an index that has every column a page of a register reads. A mailbox whose
// index is older is left off the page until it is migrated.
const multiMinVersion = 5

// Multi is the index of every mailbox of the register of a database, for a page with a sign-in. It reads with a scope
// that holds the scope of the person in each mailbox (model.Scope.Mailboxes) and gives every message an id that carries
// the number of its mailbox. A scope without that map lets nothing through. It shares the connections of the index of
// this process (its home), which is one of the mailboxes.
type Multi struct {
	home   *DB
	number int // the number of home in the register
	ttl    time.Duration

	mu     sync.Mutex
	at     time.Time
	boxes  []model.Mailbox
	dbs    map[int]*DB
	warned map[string]bool // the schemas left off the page that the log has named already (once each)
}

// box is the index of a mailbox of the register that the page shows, and its entry in the register.
func (m *Multi) box(number int) (*DB, model.Mailbox, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d := m.dbs[number]
	if d == nil {
		return nil, model.Mailbox{}, false
	}
	for _, b := range m.boxes {
		if b.Number == number {
			return d, b, true
		}
	}
	return nil, model.Mailbox{}, false
}

var _ store.Reader = (*Multi)(nil)

// NewMulti makes the reader of the register of home's database; number is the number of home in it (see Register).
func NewMulti(home *DB, number int) *Multi {
	return &Multi{home: home, number: number, ttl: 30 * time.Second}
}

// Home is the number of the mailbox of this process.
func (m *Multi) Home() int { return m.number }

// Refresh makes the next read look at the register again.
func (m *Multi) Refresh() {
	m.mu.Lock()
	m.at = time.Time{}
	m.mu.Unlock()
}

// Mailboxes lists the mailboxes of the register that a page shows, by number: those whose index exists and has every
// column the page reads, each with whether its index can hold shares and the people the whole of it is shared with. The
// list is read again at most every 30 seconds (and at once after a change made through this Multi).
func (m *Multi) Mailboxes(ctx context.Context) ([]model.Mailbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.at.IsZero() && time.Since(m.at) < m.ttl {
		return m.boxes, nil
	}
	rows, err := m.home.RegisteredMailboxes(ctx)
	if err != nil {
		return nil, err
	}
	readers, err := m.home.MailboxReaders(ctx)
	if err != nil {
		return nil, err
	}
	var boxes []model.Mailbox
	dbs := map[int]*DB{}
	for _, b := range rows {
		b.Readers = readers[b.Number]
		if !identRe.MatchString(b.Schema) || b.Number < 1 || b.Number > model.MaxMailbox {
			continue
		}
		d := &DB{pool: m.home.pool, schema: b.Schema, maxCandidates: m.home.maxCandidates, log: m.home.log}
		v, err := d.SchemaVersion(ctx)
		if err != nil {
			return nil, err
		}
		if v < multiMinVersion {
			if b.Number != m.number && !m.warned[b.Schema] { // the home is migrated by this process before it serves
				if m.warned == nil {
					m.warned = map[string]bool{}
				}
				m.warned[b.Schema] = true
				m.home.log.Warn("a mailbox of the register is left off the page: its index is missing or older than this program reads (a schema that was renamed or dropped leaves its row behind: delete the row)",
					"number", b.Number, "schema", b.Schema, "version", v)
			}
			continue
		}
		b.Shares = v >= shareMinVersion
		boxes = append(boxes, b)
		dbs[b.Number] = d
	}
	m.boxes, m.dbs, m.at = boxes, dbs, time.Now()
	return boxes, nil
}

// SetMode changes who besides the owner may see the mail of a mailbox (see DB.SetMailboxMode); by is the employee code of
// the person who changed it.
func (m *Multi) SetMode(ctx context.Context, number int, mode, by string) error {
	err := m.home.SetMailboxMode(ctx, number, mode, by)
	m.Refresh()
	return err
}

// branch is one mailbox in a statement of a Multi: its schema and number, the scope of the person in it, whether the
// person owns it, and whether its index can hold shares.
type branch struct {
	schema string
	number int
	scope  model.Scope
	own    bool
	shares bool
}

// branches are the mailboxes of the register that the scope lets something through in, the ones the person owns first,
// then by number: the order in which the copies of a mail win (a mail in two of them is shown from the first).
func (m *Multi) branches(ctx context.Context, scope model.Scope) ([]branch, error) {
	if scope.Mailboxes == nil {
		return nil, nil
	}
	boxes, err := m.Mailboxes(ctx)
	if err != nil {
		return nil, err
	}
	var out []branch
	for _, b := range boxes {
		sc, ok := scope.Mailboxes[b.Number]
		if !ok || sc.Mailboxes != nil || sc.Nothing() {
			continue
		}
		if !b.Shares { // an index without the table of the shares: its shares are none (the resolver gives it no keys either)
			sc.Shared = nil
			if sc.Nothing() {
				continue
			}
		}
		out = append(out, branch{schema: b.Schema, number: b.Number, scope: sc, own: sc.All, shares: b.Shares})
	}
	slices.SortStableFunc(out, func(a, b branch) int {
		if a.own != b.own {
			if a.own {
				return -1
			}
			return 1
		}
		return a.number - b.number
	})
	return out, nil
}

// branchCols are the columns of every part of the union, under the alias m. The read state is the owner's: the part of a
// mailbox the person does not own says false, so that nobody learns which of their mail somebody else has read.
func branchCols(b branch) string {
	unread := "m.unread"
	if !b.own {
		unread = "false AS unread"
	}
	return strconv.Itoa(b.number) + `::int AS mb, m.id, m.subject, m.sender_name, m.sender_email, m.received_at, m.folder_path,
		m.has_attachments, m.size_bytes, m.entry_id, ` + unread + `, m.search, m.body, m.recipients, m.bcc_addrs, m.people,
		m.internet_message_id`
}

// scopedUnion is the mail the person may see in all the mailboxes, as one table: the part of every mailbox under its own
// scope, without the copies of a mail that a mailbox before it holds and the person may see there too (the same
// Message-ID). Every statement that finds or counts mail of a Multi reads from it.
func scopedUnion(bs []branch, arg func(any) string) string {
	parts := make([]string, 0, len(bs))
	for i, b := range bs {
		var conds []string
		if c := scopeCond(b.scope, b.schema, "m", arg); c != "" {
			conds = append(conds, c)
		}
		for _, o := range bs[:i] {
			oc := scopeCond(o.scope, o.schema, "o", arg)
			if oc != "" {
				oc = " AND " + oc
			}
			// One look into the index of the Message-IDs for every message that is read (both sides say that the Message-ID is
			// not empty, which is what that partial index holds). OFFSET 0 keeps the planner from turning it into a join of
			// the two whole tables, which would read every message of both before the first page could be chosen.
			conds = append(conds, `NOT EXISTS (SELECT 1 FROM "`+o.schema+`".message o
				WHERE o.internet_message_id = m.internet_message_id AND o.internet_message_id <> '' AND m.internet_message_id <> ''`+oc+` OFFSET 0)`)
		}
		parts = append(parts, `SELECT `+branchCols(b)+` FROM "`+b.schema+`".message m`+whereOf(conds...))
	}
	return "(" + strings.Join(parts, "\n\tUNION ALL\n\t") + ")"
}

// pageRowsOf describes the rows of a page: for every (mb, id) pair of the relation with the given alias, which came out of the
// scoped union, the row of that message, found by its id in the index of its mailbox. Every part looks at its own mailbox
// only (a filter on the outer row that is decided before the part runs), so a page of 50 costs 50 lookups by id, whatever
// the size of the mailboxes. Joined with LATERAL. With arg, the rows also say whether the message is shared (sharedCol).
func pageRowsOf(bs []branch, outer string, arg func(any) string) string {
	parts := make([]string, 0, len(bs))
	for _, b := range bs {
		cols := branchCols(b)
		if arg != nil {
			cols += ", " + sharedCol(b, arg)
		}
		parts = append(parts, `SELECT `+cols+` FROM "`+b.schema+`".message m WHERE `+outer+`.mb = `+strconv.Itoa(b.number)+` AND m.id = `+outer+`.id`)
	}
	return "LATERAL (" + strings.Join(parts, "\n\tUNION ALL\n\t") + ")"
}

// sharedCol is the column shared of a part of a page (model.Hit.Shared): for the owner, that the message is shared with
// somebody; for anybody else, that it is shared with them (a key of their scope). It is false for an index without shares.
func sharedCol(b branch, arg func(any) string) string {
	switch keys := b.scope.SharedKeys(); {
	case !b.shares:
	case b.own:
		return `EXISTS (SELECT 1 FROM "` + b.schema + `".share sh WHERE sh.message_id = m.id) AS shared`
	case len(keys) > 0:
		return `EXISTS (SELECT 1 FROM "` + b.schema + `".share sh WHERE sh.message_id = m.id AND sh.grantee = ANY (` + arg(keys) + `::text[])) AS shared`
	}
	return `false AS shared`
}

// buildMultiSearchSQL is buildSearchSQL for the mailboxes of a register: the same three shapes, the matches chosen from the
// scoped union, described through rowsOf, with the number of the mailbox in every row and in the order of a page (after
// the id, so that one mailbox orders as buildSearchSQL does).
func buildMultiSearchSQL(bs []branch, p model.SearchParams, maxCand int) (string, []any) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	me := ""
	if addrs := (model.Scope{Addrs: p.Me}).Matchable(); len(addrs) > 0 {
		me = arg(addrs) + "::text[]"
	}
	scoped := scopedUnion(bs, arg)
	conds, tsq := searchFilters(p, arg)
	where := whereOf(conds...)

	cols := `m.mb, m.id, m.subject, m.sender_name, m.sender_email, m.received_at, m.folder_path, m.has_attachments, m.size_bytes, m.entry_id, m.unread, ` +
		roleCol("m", me) + `, m.shared`
	// The matches are chosen in the order of the index of the time in every mailbox (received_at, id): the number of the
	// mailbox is no part of that order, or the planner sorts every message instead of merging the indexes. Two messages of
	// two mailboxes with the same time to the microsecond and the same id may therefore change places between two pages.
	const pick = `m.received_at DESC NULLS LAST, m.id DESC`
	const byDate = `m.received_at DESC NULLS LAST, m.id DESC, m.mb`
	limit := arg(p.Limit + 1)
	offset := arg(p.Offset)

	switch {
	case byRelevance(p):
		capacity := arg(maxCand)
		opts := arg(headlineOpts)
		return `WITH cand AS MATERIALIZED (
	SELECT m.mb, m.id FROM ` + scoped + ` m` + where + ` ORDER BY ` + pick + ` LIMIT ` + capacity + `
), ranked AS (
	SELECT c.mb, c.id, ts_rank_cd(m.search, ` + tsq + `, 1) AS rank
	FROM cand c CROSS JOIN ` + pageRowsOf(bs, "c", nil) + ` m
	ORDER BY rank DESC, c.id DESC, c.mb LIMIT ` + limit + ` OFFSET ` + offset + `
)
SELECT ` + cols + `, ts_headline('english', translate(left(m.body, 100000), '<>', '  '), ` + tsq + `, ` + opts + `) AS snippet,
	r.rank, (SELECT count(*) FROM cand) AS candidates
FROM ranked r CROSS JOIN ` + pageRowsOf(bs, "r", arg) + ` m
ORDER BY r.rank DESC, r.id DESC, r.mb`, args

	case hasQuery(p):
		opts := arg(headlineOpts)
		return `WITH page AS (
	SELECT m.mb, m.id FROM ` + scoped + ` m` + where + ` ORDER BY ` + pick + ` LIMIT ` + limit + ` OFFSET ` + offset + `
)
SELECT ` + cols + `, ts_headline('english', translate(left(m.body, 100000), '<>', '  '), ` + tsq + `, ` + opts + `) AS snippet,
	0::real AS rank, 0::bigint AS candidates
FROM page p CROSS JOIN ` + pageRowsOf(bs, "p", arg) + ` m
ORDER BY ` + byDate, args

	default:
		return `WITH page AS (
	SELECT m.mb, m.id FROM ` + scoped + ` m` + where + ` ORDER BY ` + pick + ` LIMIT ` + limit + ` OFFSET ` + offset + `
)
SELECT ` + cols + `, left(m.body, 300) AS snippet, 0::real AS rank, 0::bigint AS candidates
FROM page p CROSS JOIN ` + pageRowsOf(bs, "p", arg) + ` m
ORDER BY ` + byDate, args
	}
}

// buildMultiCountSQL counts the messages of the scoped union that a search matches (limit as in buildCountSQL).
func buildMultiCountSQL(bs []branch, p model.SearchParams, limit int) (string, []any) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	scoped := scopedUnion(bs, arg)
	conds, _ := searchFilters(p, arg)
	from := scoped + ` m` + whereOf(conds...)
	if limit > 0 {
		return `SELECT count(*) FROM (SELECT 1 FROM ` + from + ` LIMIT ` + arg(limit) + `) c`, args
	}
	return `SELECT count(*) FROM ` + from, args
}

// Search finds mail in every mailbox the scope lets something through in, as one list.
func (m *Multi) Search(ctx context.Context, p model.SearchParams) (model.SearchResult, error) {
	start := time.Now()
	bs, err := m.branches(ctx, p.Scope)
	if err != nil {
		return model.SearchResult{}, err
	}
	if len(bs) == 0 {
		return model.SearchResult{Took: time.Since(start)}, nil
	}
	if p.Limit < 1 {
		p.Limit = 50
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	own := map[int]bool{}
	for _, b := range bs {
		own[b.number] = b.own
	}
	sql, args := buildMultiSearchSQL(bs, p, m.home.maxCandidates)
	rows, err := m.home.pool.Query(ctx, sql, args...)
	if err != nil {
		return model.SearchResult{}, err
	}
	defer rows.Close()
	var res model.SearchResult
	var candidates int64
	for rows.Next() {
		var h model.Hit
		var number int
		var received *time.Time
		var rank float32
		if err := rows.Scan(&number, &h.ID, &h.Subject, &h.SenderName, &h.SenderEmail, &received, &h.FolderPath,
			&h.HasAttachments, &h.SizeBytes, &h.EntryID, &h.Unread, &h.Role, &h.Shared, &h.Snippet, &rank, &candidates); err != nil {
			return model.SearchResult{}, err
		}
		if h.ID > model.MaxLocalID {
			return model.SearchResult{}, fmt.Errorf("message %d of mailbox %d is beyond the ids a page of a register can carry", h.ID, number)
		}
		h.ID = model.GlobalID(number, h.ID)
		h.Mailbox, h.Own = number, own[number]
		h.Unread = h.Unread && h.Own
		if received != nil {
			h.ReceivedAt = received.UTC()
		}
		h.Rank = float64(rank)
		res.Hits = append(res.Hits, h)
	}
	if err := rows.Err(); err != nil {
		return model.SearchResult{}, err
	}
	rows.Close()
	if len(res.Hits) > p.Limit {
		res.Hits = res.Hits[:p.Limit]
		res.HasMore = true
	}
	n, limit, count := pageTotal(p, len(res.Hits), res.HasMore, candidates, m.home.maxCandidates)
	if count {
		sql, args := buildMultiCountSQL(bs, p, limit)
		if err := m.home.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			return model.SearchResult{}, err
		}
	}
	res.Total = n
	res.Truncated = byRelevance(p) && res.Total >= int64(m.home.maxCandidates)
	res.Took = time.Since(start)
	return res, nil
}

// route finds the index and the scope of a message of a page of the register; ok is false when the scope lets nothing of
// its mailbox through or the page has no such mailbox (the message then does not exist for the person).
func (m *Multi) route(ctx context.Context, g int64, scope model.Scope) (d *DB, id int64, number int, sc model.Scope, ok bool, err error) {
	if scope.Mailboxes == nil || g < 1 {
		return nil, 0, 0, model.Scope{}, false, nil
	}
	number, id = model.SplitID(g)
	sc, found := scope.Mailboxes[number]
	if !found || sc.Mailboxes != nil || sc.Nothing() || id < 1 {
		return nil, 0, 0, model.Scope{}, false, nil
	}
	if _, err := m.Mailboxes(ctx); err != nil {
		return nil, 0, 0, model.Scope{}, false, err
	}
	d, b, found := m.box(number)
	if !found {
		return nil, 0, 0, model.Scope{}, false, nil
	}
	if !b.Shares { // as in branches
		sc.Shared = nil
		if sc.Nothing() {
			return nil, 0, 0, model.Scope{}, false, nil
		}
	}
	return d, id, number, sc, true, nil
}

// Message returns one message of a mailbox of the register, or store.ErrNotFound as DB.Message does.
func (m *Multi) Message(ctx context.Context, g int64, scope model.Scope) (model.Message, error) {
	d, id, number, sc, ok, err := m.route(ctx, g, scope)
	if err != nil {
		return model.Message{}, err
	}
	if !ok {
		return model.Message{}, store.ErrNotFound
	}
	msg, err := d.Message(ctx, id, sc)
	if err != nil {
		return model.Message{}, err
	}
	msg.ID, msg.Mailbox, msg.Own = g, number, sc.All
	if _, b, ok := m.box(number); ok && b.Shares {
		if msg.Shared, err = d.shared(ctx, id, sc); err != nil {
			return model.Message{}, err
		}
	}
	return msg, nil
}

// MessageAttachments lists the attachments of a message of a mailbox of the register; none outside the scope.
func (m *Multi) MessageAttachments(ctx context.Context, g int64, scope model.Scope) ([]model.AttachmentRef, error) {
	d, id, _, sc, ok, err := m.route(ctx, g, scope)
	if err != nil || !ok {
		return nil, err
	}
	return d.MessageAttachments(ctx, id, sc)
}

// MessageHTML returns the HTML of a message of a mailbox of the register, or store.ErrNotFound as DB.MessageHTML does.
func (m *Multi) MessageHTML(ctx context.Context, g int64, scope model.Scope) (model.MessageHTML, error) {
	d, id, _, sc, ok, err := m.route(ctx, g, scope)
	if err != nil {
		return model.MessageHTML{}, err
	}
	if !ok {
		return model.MessageHTML{}, store.ErrNotFound
	}
	return d.MessageHTML(ctx, id, sc)
}

// Status describes a mailbox that the person owns: the one of this process when they own it, else the first by number.
// Somebody who owns none gets store.ErrOwnerOnly.
func (m *Multi) Status(ctx context.Context, scope model.Scope) (model.Status, error) {
	bs, err := m.branches(ctx, scope)
	if err != nil {
		return model.Status{}, err
	}
	pick := -1
	for i, b := range bs {
		if b.own && (pick < 0 || b.number == m.number) {
			pick = i
		}
	}
	if pick < 0 {
		return model.Status{}, store.ErrOwnerOnly
	}
	m.mu.Lock()
	d := m.dbs[bs[pick].number]
	m.mu.Unlock()
	if d == nil {
		return model.Status{}, store.ErrOwnerOnly
	}
	st, err := d.Status(ctx, model.AllMail())
	st.Number = bs[pick].number
	return st, err
}

// Count is the number of messages the person may see in all the mailboxes, a mail in two of them once.
func (m *Multi) Count(ctx context.Context, scope model.Scope) (int64, error) {
	bs, err := m.branches(ctx, scope)
	if err != nil || len(bs) == 0 {
		return 0, err
	}
	sql, args := buildMultiCountSQL(bs, model.SearchParams{}, 0)
	var n int64
	err = m.home.pool.QueryRow(ctx, sql, args...).Scan(&n)
	return n, err
}

// Folders lists the folders that hold mail the person may see in any of the mailboxes, with the number of those messages
// (a folder path names its data file, so the folders of two mailboxes rarely meet; when they do, the numbers are added).
func (m *Multi) Folders(ctx context.Context, scope model.Scope) ([]model.FolderCount, error) {
	bs, err := m.branches(ctx, scope)
	if err != nil {
		return nil, err
	}
	sum := map[string]int64{}
	for _, b := range bs {
		m.mu.Lock()
		d := m.dbs[b.number]
		m.mu.Unlock()
		if d == nil {
			continue
		}
		fs, err := d.Folders(ctx, b.scope)
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			sum[f.Path] += f.Count
		}
	}
	out := make([]model.FolderCount, 0, len(sum))
	for p, n := range sum {
		out = append(out, model.FolderCount{Path: p, Count: n})
	}
	slices.SortFunc(out, func(a, b model.FolderCount) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}
