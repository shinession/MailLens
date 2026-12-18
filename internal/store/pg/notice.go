package pg

import (
	"context"
	"fmt"
	"time"

	"maillens/internal/model"
	"maillens/internal/store"
)

var _ store.Notices = (*DB)(nil)

// UnreadDue returns the unread messages of one folder of one store that the query lets through: received at or before
// ReceivedBefore and after ReceivedAfter, with no outcome of the hook yet, oldest first. Only the owner of the mailbox
// (the scope of all mail) may ask: the hook acts for the owner, and a read of mail text that is not inside a scope is not
// handed to anybody else.
func (d *DB) UnreadDue(ctx context.Context, scope model.Scope, q model.NoticeQuery) ([]model.NoticeMail, error) {
	if !scope.All {
		return nil, store.ErrOwnerOnly
	}
	chars, limit := max(q.BodyChars, 0), q.Limit
	if limit < 1 {
		limit = 1
	}
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT m.id, m.store_key, m.entry_id, m.received_at, m.sender_name, m.sender_email, m.subject, left(m.body, $7)
		FROM {s}.message m
		WHERE m.unread AND m.store_key = $1 AND m.folder_path = $2
			AND m.received_at <= $3 AND m.received_at > $4
			AND NOT EXISTS (SELECT 1 FROM {s}.hook_notice h WHERE h.hook = $5 AND h.message_id = m.id)
		ORDER BY m.received_at, m.id
		LIMIT $6`), q.StoreKey, q.FolderPath, q.ReceivedBefore, q.ReceivedAfter, q.Hook, limit, chars)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.NoticeMail
	for rows.Next() {
		var m model.NoticeMail
		var received *time.Time
		if err := rows.Scan(&m.ID, &m.StoreKey, &m.EntryID, &received, &m.SenderName, &m.SenderEmail, &m.Subject, &m.Excerpt); err != nil {
			return nil, err
		}
		if received != nil {
			m.ReceivedAt = received.UTC()
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// DueByID returns the messages of ids that are still unread in the index and have no outcome of the hook yet, oldest
// first, with the first bodyChars characters of their text. The page uses it to write the notice of a client itself (the
// client names the mails, the page reads them from the index of the client's mailbox); like UnreadDue only the scope of all
// mail may ask.
func (d *DB) DueByID(ctx context.Context, scope model.Scope, hook string, ids []int64, bodyChars int) ([]model.NoticeMail, error) {
	if !scope.All {
		return nil, store.ErrOwnerOnly
	}
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT m.id, m.store_key, m.entry_id, m.received_at, m.sender_name, m.sender_email, m.subject, left(m.body, $3)
		FROM {s}.message m
		WHERE m.id = ANY($1) AND m.unread
			AND NOT EXISTS (SELECT 1 FROM {s}.hook_notice h WHERE h.hook = $2 AND h.message_id = m.id)
		ORDER BY m.received_at, m.id`), ids, hook, max(bodyChars, 0))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.NoticeMail
	for rows.Next() {
		var m model.NoticeMail
		var received *time.Time
		if err := rows.Scan(&m.ID, &m.StoreKey, &m.EntryID, &received, &m.SenderName, &m.SenderEmail, &m.Subject, &m.Excerpt); err != nil {
			return nil, err
		}
		if received != nil {
			m.ReceivedAt = received.UTC()
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SaveNotices records what a hook decided about messages. For a sent notice every message gets the same batch number, so
// that the notices can be counted; a message that no longer exists, or that has an outcome already, is left alone.
func (d *DB) SaveNotices(ctx context.Context, hook, outcome string, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	switch outcome {
	case model.NoticeSent, model.NoticeRead, model.NoticeGone, model.NoticeSkipped, model.NoticeFailed:
	default:
		return fmt.Errorf("unknown outcome %q of a notice", outcome)
	}
	var batch any // NULL unless the notice was sent
	if outcome == model.NoticeSent {
		var b int64
		if err := d.pool.QueryRow(ctx, d.q(`SELECT nextval('{s}.hook_notice_batch_seq')`)).Scan(&b); err != nil {
			return err
		}
		batch = b
	}
	_, err := d.pool.Exec(ctx, d.q(`
		INSERT INTO {s}.hook_notice (hook, message_id, outcome, batch)
		SELECT $1, m.id, $2, $3 FROM {s}.message m WHERE m.id = ANY($4)
		ON CONFLICT (hook, message_id) DO NOTHING`), hook, outcome, batch, ids)
	return err
}

// NoticesSent is how many notices the hook sent since the time.
func (d *DB) NoticesSent(ctx context.Context, hook string, since time.Time) (int, error) {
	var n int
	err := d.pool.QueryRow(ctx, d.q(`
		SELECT count(DISTINCT batch) FROM {s}.hook_notice WHERE hook = $1 AND outcome = 'sent' AND decided_at > $2`), hook, since).Scan(&n)
	return n, err
}

// LockNotices takes the lock of one hook, which a tick of the hook holds while it looks at the mail and sends: two
// processes on the same database must not tell about the same mail twice. It is a lock of the session, like the one of the
// sync, and is not the lock of the sync (a notice does not wait for a sync).
func (d *DB) LockNotices(ctx context.Context, hook string) (func(), error) {
	conn, err := d.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	key := d.schema + "/hook/" + hook
	var ok bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, key).Scan(&ok); err != nil {
		conn.Release()
		return nil, err
	}
	if !ok {
		conn.Release()
		return nil, store.ErrLocked
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext($1))`, key)
		conn.Release()
	}, nil
}
