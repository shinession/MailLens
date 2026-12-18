package pg

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"maillens/internal/model"
	"maillens/internal/store"
)

// PendingAttachments returns the stored messages of a store that have attachments which were not looked at yet, newest
// first. Messages that could not be read are left out: there is nothing to open. With retry, messages that have an
// attachment in the state "error" are put back first.
func (d *DB) PendingAttachments(ctx context.Context, storeKey string, retry bool) ([]model.PendingMessage, error) {
	if retry {
		if _, err := d.pool.Exec(ctx, d.q(`
			UPDATE {s}.message SET attachments_done_at = NULL
			WHERE store_key = $1 AND attachments_done_at IS NOT NULL
			  AND id IN (SELECT message_id FROM {s}.message_attachment WHERE state = $2)`), storeKey, model.AttError); err != nil {
			return nil, err
		}
	}
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT id, entry_id FROM {s}.message
		WHERE store_key = $1 AND has_attachments AND attachments_done_at IS NULL AND fetch_error = ''
		ORDER BY received_at DESC NULLS LAST, id DESC`), storeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.PendingMessage
	for rows.Next() {
		var p model.PendingMessage
		if err := rows.Scan(&p.ID, &p.EntryID); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveAttachments replaces the attachment records of a message and marks its attachments as done, in one transaction.
func (d *DB) SaveAttachments(ctx context.Context, messageID int64, rows []model.AttachmentRow) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, d.q(`UPDATE {s}.message SET attachments_done_at = now() WHERE id = $1`), messageID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	if _, err := tx.Exec(ctx, d.q(`DELETE FROM {s}.message_attachment WHERE message_id = $1`), messageID); err != nil {
		return err
	}
	addFile := d.q(`INSERT INTO {s}.attachment (uid, md5, type, size_bytes) VALUES ($1,$2,$3,$4) ON CONFLICT (uid) DO NOTHING`)
	addRef := d.q(`INSERT INTO {s}.message_attachment (message_id, position, file_name, size_bytes, uid, state) VALUES ($1,$2,$3,$4,$5,$6)`)
	for _, r := range rows {
		var uid any
		if r.UID != "" {
			uid = r.UID
			if _, err := tx.Exec(ctx, addFile, r.UID, r.MD5, r.Type, r.Size); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, addRef, messageID, r.Position, cleanText(r.FileName), r.Size, uid, r.State); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// MessageAttachments lists the attachments of a stored message in Outlook's order. A message outside the scope has none.
func (d *DB) MessageAttachments(ctx context.Context, id int64, scope model.Scope) ([]model.AttachmentRef, error) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where := whereOf("ma.message_id = "+arg(id), scopeCond(scope, d.schema, "m", arg))
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT ma.position, ma.file_name, ma.size_bytes, coalesce(ma.uid, ''), ma.state
		FROM {s}.message_attachment ma JOIN {s}.message m ON m.id = ma.message_id`+where+` ORDER BY ma.position`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AttachmentRef
	for rows.Next() {
		var a model.AttachmentRef
		if err := rows.Scan(&a.Position, &a.FileName, &a.Size, &a.UID, &a.State); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Orphans lists the attachment files that no message refers to and that were added before the given time.
func (d *DB) Orphans(ctx context.Context, addedBefore time.Time) ([]model.StoredAttachment, error) {
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT a.uid, a.size_bytes FROM {s}.attachment a
		WHERE a.added_at < $1 AND NOT EXISTS (SELECT 1 FROM {s}.message_attachment m WHERE m.uid = a.uid)
		  AND NOT EXISTS (SELECT 1 FROM {s}.message_inline i WHERE i.uid = a.uid)
		ORDER BY a.added_at, a.uid`), addedBefore.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.StoredAttachment
	for rows.Next() {
		var a model.StoredAttachment
		if err := rows.Scan(&a.UID, &a.Size); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AttachmentTotal is how many attachment files the index knows.
func (d *DB) AttachmentTotal(ctx context.Context) (int64, error) {
	var n int64
	err := d.pool.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.attachment`)).Scan(&n)
	return n, err
}

// ForgetAttachment removes the record of an attachment file when no message refers to it.
func (d *DB) ForgetAttachment(ctx context.Context, uid string) (bool, error) {
	tag, err := d.pool.Exec(ctx, d.q(`
		DELETE FROM {s}.attachment a WHERE a.uid = $1
		  AND NOT EXISTS (SELECT 1 FROM {s}.message_attachment m WHERE m.uid = a.uid)
		  AND NOT EXISTS (SELECT 1 FROM {s}.message_inline i WHERE i.uid = a.uid)`), uid)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23503" { // a message started to refer to it meanwhile
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}
