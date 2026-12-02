package pg

import (
	"context"

	"maillens/internal/model"
	"maillens/internal/store"
)

// PendingRecipients returns the stored messages of a store whose recipients were not read yet, newest first. Messages
// that could not be read are left out: there is nothing to open.
func (d *DB) PendingRecipients(ctx context.Context, storeKey string) ([]model.PendingMessage, error) {
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT id, entry_id, sender_email FROM {s}.message
		WHERE store_key = $1 AND recipients_done_at IS NULL AND fetch_error = ''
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

// SaveRecipients stores who a message is about and its Bcc list, and marks its recipients as done.
func (d *DB) SaveRecipients(ctx context.Context, messageID int64, u model.RecipientsUpdate) error {
	tag, err := d.pool.Exec(ctx, d.q(`
		UPDATE {s}.message SET people = $2, bcc_addrs = $3, bcc_names = $4, recipients_done_at = now() WHERE id = $1`),
		messageID, textArray(u.People), textArray(u.BccAddrs), cleanText(u.BccNames))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}
