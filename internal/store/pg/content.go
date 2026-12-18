package pg

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
	"maillens/internal/store"
)

// PendingContent returns the stored messages of a store whose layout, pictures and recipients (to show) were not read yet,
// newest first. Messages that could not be read are left out: there is nothing to open. With retry, messages that have a
// picture in the state "error" are put back first.
func (d *DB) PendingContent(ctx context.Context, storeKey string, retry bool) ([]model.PendingMessage, error) {
	if retry {
		if _, err := d.pool.Exec(ctx, d.q(`
			UPDATE {s}.message SET content_done_at = NULL
			WHERE store_key = $1 AND content_done_at IS NOT NULL
			  AND id IN (SELECT message_id FROM {s}.message_inline WHERE state = $2)`), storeKey, model.AttError); err != nil {
			return nil, err
		}
	}
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT id, entry_id, sender_email FROM {s}.message
		WHERE store_key = $1 AND content_done_at IS NULL AND fetch_error = ''
		ORDER BY received_at DESC NULLS LAST, id DESC`), storeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.PendingMessage
	for rows.Next() {
		var p model.PendingMessage
		if err := rows.Scan(&p.ID, &p.EntryID, &p.SenderEmail); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SaveContent stores what the content pass learned about a message and marks the message as done, in one transaction: its
// HTML, who it went to (when Outlook said so) and the pictures its HTML shows, which replace the ones it had.
func (d *DB) SaveContent(ctx context.Context, messageID int64, u model.ContentUpdate) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, d.q(`
		UPDATE {s}.message SET body_html = $2, recipients = CASE WHEN $3::boolean THEN $4::jsonb ELSE recipients END,
			content_done_at = now()
		WHERE id = $1`), messageID, cleanText(u.HTML), u.RecipientsRead, string(model.EncodeRecipients(u.Recipients)))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	if _, err := tx.Exec(ctx, d.q(`DELETE FROM {s}.message_inline WHERE message_id = $1`), messageID); err != nil {
		return err
	}
	addFile := d.q(`INSERT INTO {s}.attachment (uid, md5, type, size_bytes) VALUES ($1,$2,$3,$4) ON CONFLICT (uid) DO NOTHING`)
	addRef := d.q(`INSERT INTO {s}.message_inline (message_id, content_id, position, file_name, size_bytes, uid, state)
		VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (message_id, content_id) DO NOTHING`)
	for _, r := range u.Inline {
		var uid any
		if r.UID != "" {
			uid = r.UID
			if _, err := tx.Exec(ctx, addFile, r.UID, r.MD5, r.Type, r.Size); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, addRef, messageID, cleanText(r.ContentID), r.Position, cleanText(r.FileName), r.Size, uid, r.State); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// MessageHTML returns the HTML of a message with the pictures that it can show, or store.ErrNotFound when there is no such
// message inside the scope. A message without HTML (a plain text mail, or one the content pass has not read yet) has an
// empty text.
func (d *DB) MessageHTML(ctx context.Context, id int64, scope model.Scope) (model.MessageHTML, error) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	var out model.MessageHTML
	where := whereOf("m.id = "+arg(id), scopeCond(scope, d.schema, "m", arg))
	err := d.pool.QueryRow(ctx, d.q(`SELECT m.body_html FROM {s}.message m`+where), args...).Scan(&out.HTML)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.MessageHTML{}, store.ErrNotFound
	}
	if err != nil {
		return model.MessageHTML{}, err
	}
	if out.HTML == "" {
		return out, nil
	}

	args = nil
	where = whereOf("i.message_id = "+arg(id), scopeCond(scope, d.schema, "m", arg), "i.uid IS NOT NULL")
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT i.content_id, i.uid, i.size_bytes
		FROM {s}.message_inline i JOIN {s}.message m ON m.id = i.message_id`+where+` ORDER BY i.content_id`), args...)
	if err != nil {
		return model.MessageHTML{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var r model.InlineRef
		if err := rows.Scan(&r.ContentID, &r.UID, &r.Size); err != nil {
			return model.MessageHTML{}, err
		}
		out.Inline = append(out.Inline, r)
	}
	return out, rows.Err()
}
