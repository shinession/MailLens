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

// SharedMails lists the messages that are shared, in every mailbox the person owns whose index can hold shares: the most
// recently shared first, at most limit of them, each with its shares.
func (m *Multi) SharedMails(ctx context.Context, scope model.Scope, limit int) ([]model.SharedMail, error) {
	if limit < 1 {
		limit = 500
	}
	bs, err := m.branches(ctx, scope)
	if err != nil {
		return nil, err
	}
	type mail struct {
		model.SharedMail
		last time.Time
	}
	var all []mail
	for _, b := range bs {
		if !b.own || !b.shares {
			continue
		}
		d, _, ok := m.box(b.number)
		if !ok {
			continue
		}
		rows, err := m.home.pool.Query(ctx, d.q(`SELECT m.id, m.subject, m.sender_name, m.sender_email, m.received_at,
				array_agg(s.grantee ORDER BY s.grantee), array_agg(s.shared_by ORDER BY s.grantee), array_agg(s.shared_at ORDER BY s.grantee),
				max(s.shared_at)
			FROM {s}.share s JOIN {s}.message m ON m.id = s.message_id
			GROUP BY m.id ORDER BY max(s.shared_at) DESC, m.id DESC LIMIT $1`), limit)
		if err != nil {
			return nil, err
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (mail, error) {
			var x mail
			var received *time.Time
			var keys, bys []string
			var ats []time.Time
			if err := r.Scan(&x.ID, &x.Subject, &x.SenderName, &x.SenderEmail, &received, &keys, &bys, &ats, &x.last); err != nil {
				return x, err
			}
			x.ID, x.Mailbox = model.GlobalID(b.number, x.ID), b.number
			if received != nil {
				x.ReceivedAt = received.UTC()
			}
			for i := range keys {
				x.Shares = append(x.Shares, model.Share{Key: keys[i], By: bys[i], At: ats[i].UTC()})
			}
			return x, nil
		})
		if err != nil {
			return nil, err
		}
		all = append(all, got...)
	}
	slices.SortStableFunc(all, func(a, b mail) int {
		if c := b.last.Compare(a.last); c != 0 {
			return c
		}
		return cmp.Compare(b.ID, a.ID)
	})
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]model.SharedMail, 0, len(all))
	for _, x := range all {
		out = append(out, x.SharedMail)
	}
	return out, nil
}
