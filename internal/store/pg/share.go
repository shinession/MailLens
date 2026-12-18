package pg

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
	"maillens/internal/store"
)

// The owner of a mailbox of the register can share single messages of it: with named people (their address) or with
// everybody who signs in (model.ShareEveryone). A share lets the person see the message on the page as if they were part
// of it, whatever the mode of the mailbox; what only the owner sees of a message (its Bcc list, its read state) stays the
// owner's. The shares are rows of the table share in the index of the mailbox (migration 6), so they go with the message,
// and the page of the register writes them there. Nothing here logs an address or a subject.

// ErrSharesUnavailable means that the index of the mailbox cannot hold shares yet: the maillens that syncs it is older than
// the version that made the table, and has not migrated it.
var ErrSharesUnavailable = errors.New("the index of the mailbox cannot hold shares yet (the maillens that syncs it is older)")

// shared says whether a message is shared: with anybody for a scope of the owner, else under a key of the scope.
func (d *DB) shared(ctx context.Context, id int64, sc model.Scope) (bool, error) {
	var keys []string
	if !sc.All {
		if keys = sc.SharedKeys(); len(keys) == 0 {
			return false, nil
		}
	}
	var ok bool
	err := d.pool.QueryRow(ctx, d.q(`SELECT EXISTS (SELECT 1 FROM {s}.share WHERE message_id = $1 AND ($2::text[] IS NULL OR grantee = ANY ($2)))`), id, keys).Scan(&ok)
	return ok, err
}

// shareTarget is a mailbox that a request to share or to take back shares touches: its index and the ids in it.
type shareTarget struct {
	db  *DB
	ids []int64
}

// shareTargets sorts ids of the page by mailbox. Every mailbox must be one the person owns (else store.ErrOwnerOnly, also for
// a mailbox the page does not show) whose index can hold shares (else ErrSharesUnavailable): a request is done whole or not
// at all.
func (m *Multi) shareTargets(ctx context.Context, scope model.Scope, ids []int64) ([]shareTarget, error) {
	if _, err := m.Mailboxes(ctx); err != nil {
		return nil, err
	}
	by := map[int]*shareTarget{}
	var order []int
	for _, g := range ids {
		number, id := model.SplitID(g)
		if g < 1 || id < 1 || !scope.Owns(number) {
			return nil, store.ErrOwnerOnly
		}
		t := by[number]
		if t == nil {
			d, b, ok := m.box(number)
			if !ok {
				return nil, store.ErrOwnerOnly
			}
			if !b.Shares {
				return nil, ErrSharesUnavailable
			}
			t = &shareTarget{db: d}
			by[number] = t
			order = append(order, number)
		}
		if !slices.Contains(t.ids, id) {
			t.ids = append(t.ids, id)
		}
	}
	slices.Sort(order)
	out := make([]shareTarget, 0, len(order))
	for _, n := range order {
		out = append(out, *by[n])
	}
	return out, nil
}

// cleanKeys are the keys in their stored form, each once; ok is false when one of them is no key.
func cleanKeys(keys []string) (out []string, ok bool) {
	for _, k := range keys {
		k, valid := model.ShareKey(k)
		if !valid {
			return nil, false
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, true
}

// Share lets the people with the keys (addresses, or model.ShareEveryone) see the messages (ids of the page), which must all
// be in mailboxes the person who asks owns; by is their employee code. It returns how many of the messages exist (an id
// that is not there any more is passed over) and how many shares are new. All of it is one transaction.
func (m *Multi) Share(ctx context.Context, scope model.Scope, ids []int64, keys []string, by string) (messages, added int64, err error) {
	keys, ok := cleanKeys(keys)
	if !ok || len(keys) == 0 {
		return 0, 0, errors.New("a share needs keys that are addresses or the key of everybody")
	}
	targets, err := m.shareTargets(ctx, scope, ids)
	if err != nil {
		return 0, 0, err
	}
	err = pgx.BeginFunc(ctx, m.home.pool, func(tx pgx.Tx) error {
		for _, t := range targets {
			var n, a int64
			if err := tx.QueryRow(ctx, t.db.q(`WITH ins AS (
				INSERT INTO {s}.share (message_id, grantee, shared_by)
				SELECT m.id, k, $3 FROM {s}.message m CROSS JOIN unnest($2::text[]) AS k WHERE m.id = ANY ($1)
				ON CONFLICT (message_id, grantee) DO NOTHING RETURNING 1
			) SELECT (SELECT count(*) FROM {s}.message WHERE id = ANY ($1)), (SELECT count(*) FROM ins)`),
				t.ids, keys, strings.TrimSpace(by)).Scan(&n, &a); err != nil {
				return err
			}
			messages, added = messages+n, added+a
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return messages, added, nil
}

// Unshare takes shares back from the messages (ids of the page, in mailboxes the person owns): the shares under the keys, or
// every share of the messages when keys is empty. It returns how many shares went.
func (m *Multi) Unshare(ctx context.Context, scope model.Scope, ids []int64, keys []string) (removed int64, err error) {
	keys, ok := cleanKeys(keys)
	if !ok {
		return 0, errors.New("a key of a share is neither an address nor the key of everybody")
	}
	targets, err := m.shareTargets(ctx, scope, ids)
	if err != nil {
		return 0, err
	}
	var all []string // nil: every key
	if len(keys) > 0 {
		all = keys
	}
	err = pgx.BeginFunc(ctx, m.home.pool, func(tx pgx.Tx) error {
		for _, t := range targets {
			tag, err := tx.Exec(ctx, t.db.q(`DELETE FROM {s}.share WHERE message_id = ANY ($1) AND ($2::text[] IS NULL OR grantee = ANY ($2))`), t.ids, all)
			if err != nil {
				return err
			}
			removed += tag.RowsAffected()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}

// SharesOf lists the shares of a message of a mailbox the person owns, by key; store.ErrOwnerOnly for any other message.
func (m *Multi) SharesOf(ctx context.Context, scope model.Scope, g int64) ([]model.Share, error) {
	targets, err := m.shareTargets(ctx, scope, []int64{g})
	if err != nil {
		return nil, err
	}
	t := targets[0]
	rows, err := m.home.pool.Query(ctx, t.db.q(`SELECT grantee, shared_by, shared_at FROM {s}.share WHERE message_id = $1 ORDER BY grantee`), t.ids[0])
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.Share, error) {
		var s model.Share
		err := r.Scan(&s.Key, &s.By, &s.At)
		s.At = s.At.UTC()
		return s, err
	})
}

// sharedSelect lists the shared messages of one index under the conditions of where (on s, the shares, and m, the messages):
// every message with the shares the conditions let through, the most recently shared first, at most limit (the last
// placeholder) of them, and in every row how many messages the whole list holds.
func sharedSelect(where string, limitArg string) string {
	return `SELECT m.id, m.subject, m.sender_name, m.sender_email, m.received_at,
			array_agg(s.grantee ORDER BY s.grantee), array_agg(s.shared_by ORDER BY s.grantee), array_agg(s.shared_at ORDER BY s.grantee),
			max(s.shared_at), count(*) OVER ()
		FROM {s}.share s JOIN {s}.message m ON m.id = s.message_id` + where + `
		GROUP BY m.id ORDER BY max(s.shared_at) DESC, m.id DESC LIMIT ` + limitArg
}

// textCond is the condition of SharedQuery.Text on the message m: its subject or its sender holds the text. The pattern
// goes in as the argument at the placeholder; NULL lets everything through.
func textCond(ph string) string {
	return `(` + ph + `::text IS NULL OR m.subject ILIKE ` + ph + ` ESCAPE '!' OR m.sender_name ILIKE ` + ph + ` ESCAPE '!' OR m.sender_email ILIKE ` + ph + ` ESCAPE '!')`
}

// textPattern is the argument of textCond: nil for no text.
func textPattern(text string) any {
	if text = strings.TrimSpace(text); text == "" {
		return nil
	}
	return "%" + escapeLike(text) + "%"
}

// sharedMail is a row of sharedSelect with the time it was last shared, for the order of a list over several indexes.
type sharedMail struct {
	model.SharedMail
	last time.Time
}

// collectShared reads the rows of sharedSelect of the mailbox with the number, and how many messages its whole list holds.
func collectShared(rows pgx.Rows, number int) ([]sharedMail, int64, error) {
	var total int64
	got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (sharedMail, error) {
		var x sharedMail
		var received *time.Time
		var keys, bys []string
		var ats []time.Time
		if err := r.Scan(&x.ID, &x.Subject, &x.SenderName, &x.SenderEmail, &received, &keys, &bys, &ats, &x.last, &total); err != nil {
			return x, err
		}
		x.ID, x.Mailbox = model.GlobalID(number, x.ID), number
		if received != nil {
			x.ReceivedAt = received.UTC()
		}
		for i := range keys {
			x.Shares = append(x.Shares, model.Share{Key: keys[i], By: bys[i], At: ats[i].UTC()})
		}
		return x, nil
	})
	return got, total, err
}

// pageOf orders the messages of several indexes, the most recently shared first, and keeps the part of q.
func pageOf(all []sharedMail, total int64, q model.SharedQuery) model.SharedPage {
	slices.SortStableFunc(all, func(a, b sharedMail) int {
		if c := b.last.Compare(a.last); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if q.Offset >= len(all) {
		all = nil
	} else {
		all = all[q.Offset:]
	}
	if len(all) > q.Limit {
		all = all[:q.Limit]
	}
	out := model.SharedPage{Mails: make([]model.SharedMail, 0, len(all)), Total: total}
	for _, x := range all {
		out.Mails = append(out.Mails, x.SharedMail)
	}
	return out
}

// sharedQuery checks the part a list of shared messages asks for.
func sharedQuery(q model.SharedQuery) (model.SharedQuery, error) {
	if q.Limit < 1 {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Key != "" {
		k, ok := model.ShareKey(q.Key)
		if !ok {
			return q, errors.New("the key of a share is neither an address nor the key of everybody")
		}
		q.Key = k
	}
	return q, nil
}

// SharedMails lists the messages that are shared, in every mailbox the person owns whose index can hold shares: those
// shared under q.Key (any key when it is empty) whose subject or sender holds q.Text, the most recently shared first, the
// part of q, each with all its shares, and how many the whole list holds.
func (m *Multi) SharedMails(ctx context.Context, scope model.Scope, q model.SharedQuery) (model.SharedPage, error) {
	q, err := sharedQuery(q)
	if err != nil {
		return model.SharedPage{}, err
	}
	bs, err := m.branches(ctx, scope)
	if err != nil {
		return model.SharedPage{}, err
	}
	var key any
	if q.Key != "" {
		key = q.Key
	}
	var all []sharedMail
	var total int64
	for _, b := range bs {
		if !b.own || !b.shares {
			continue
		}
		d, _, ok := m.box(b.number)
		if !ok {
			continue
		}
		rows, err := m.home.pool.Query(ctx, d.q(sharedSelect(`
		WHERE ($1::text IS NULL OR EXISTS (SELECT 1 FROM {s}.share k WHERE k.message_id = m.id AND k.grantee = $1)) AND `+textCond("$2"), "$3")),
			key, textPattern(q.Text), q.Offset+q.Limit)
		if err != nil {
			return model.SharedPage{}, err
		}
		got, n, err := collectShared(rows, b.number)
		if err != nil {
			return model.SharedPage{}, err
		}
		all, total = append(all, got...), total+n
	}
	return pageOf(all, total, q), nil
}

// SharedWithMe lists the messages that the owners of the other mailboxes shared with the person or with everybody who signs
// in (the keys of their scope): those whose subject or sender holds q.Text, the most recently shared first, the part of q,
// each with the shares that are the person's (never whom else a message is shared with), and how many the whole list holds.
func (m *Multi) SharedWithMe(ctx context.Context, scope model.Scope, q model.SharedQuery) (model.SharedPage, error) {
	q, err := sharedQuery(q)
	if err != nil {
		return model.SharedPage{}, err
	}
	bs, err := m.branches(ctx, scope)
	if err != nil {
		return model.SharedPage{}, err
	}
	var all []sharedMail
	var total int64
	for _, b := range bs {
		keys := b.scope.SharedKeys()
		if b.own || !b.shares || len(keys) == 0 {
			continue
		}
		d, _, ok := m.box(b.number)
		if !ok {
			continue
		}
		rows, err := m.home.pool.Query(ctx, d.q(sharedSelect(`
		WHERE s.grantee = ANY ($1::text[]) AND `+textCond("$2"), "$3")), keys, textPattern(q.Text), q.Offset+q.Limit)
		if err != nil {
			return model.SharedPage{}, err
		}
		got, n, err := collectShared(rows, b.number)
		if err != nil {
			return model.SharedPage{}, err
		}
		all, total = append(all, got...), total+n
	}
	return pageOf(all, total, q), nil
}

// ShareCounts says, for the mailboxes the person owns, how many messages are shared under every key (everybody first,
// then the most), and how many messages are shared at all.
func (m *Multi) ShareCounts(ctx context.Context, scope model.Scope) ([]model.ShareCount, int64, error) {
	bs, err := m.branches(ctx, scope)
	if err != nil {
		return nil, 0, err
	}
	by := map[string]int64{}
	var mails int64
	for _, b := range bs {
		if !b.own || !b.shares {
			continue
		}
		d, _, ok := m.box(b.number)
		if !ok {
			continue
		}
		rows, err := m.home.pool.Query(ctx, d.q(`SELECT grantee, count(*), (SELECT count(DISTINCT message_id) FROM {s}.share) FROM {s}.share GROUP BY grantee`))
		if err != nil {
			return nil, 0, err
		}
		var n int64
		for rows.Next() {
			var k string
			var c int64
			if err := rows.Scan(&k, &c, &n); err != nil {
				rows.Close()
				return nil, 0, err
			}
			by[k] += c
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, 0, err
		}
		mails += n
	}
	out := make([]model.ShareCount, 0, len(by))
	for k, c := range by {
		out = append(out, model.ShareCount{Key: k, Mails: c})
	}
	slices.SortFunc(out, func(a, b model.ShareCount) int {
		if (a.Key == model.ShareEveryone) != (b.Key == model.ShareEveryone) {
			if a.Key == model.ShareEveryone {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(b.Mails, a.Mails); c != 0 {
			return c
		}
		return cmp.Compare(a.Key, b.Key)
	})
	return out, mails, nil
}

// UnshareAll takes back every share under the keys (addresses, or model.ShareEveryone) in all the mailboxes the person owns:
// whatever single messages were shared with those people. It needs at least one key. It returns how many shares went.
func (m *Multi) UnshareAll(ctx context.Context, scope model.Scope, keys []string) (int64, error) {
	keys, ok := cleanKeys(keys)
	if !ok || len(keys) == 0 {
		return 0, errors.New("taking back all shares of people needs their keys")
	}
	bs, err := m.branches(ctx, scope)
	if err != nil {
		return 0, err
	}
	var removed int64
	err = pgx.BeginFunc(ctx, m.home.pool, func(tx pgx.Tx) error {
		for _, b := range bs {
			if !b.own || !b.shares {
				continue
			}
			d, _, ok := m.box(b.number)
			if !ok {
				continue
			}
			tag, err := tx.Exec(ctx, d.q(`DELETE FROM {s}.share WHERE grantee = ANY ($1)`), keys)
			if err != nil {
				return err
			}
			removed += tag.RowsAffected()
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}
