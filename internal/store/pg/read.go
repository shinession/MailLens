package pg

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
	"maillens/internal/store"
)

// Message returns one stored message with its whole body, or store.ErrNotFound when there is none with that id inside the
// scope.
func (d *DB) Message(ctx context.Context, id int64, scope model.Scope) (model.Message, error) {
	var m model.Message
	var received, modified *time.Time
	var importance int16
	var recipients []byte
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where := whereOf("m.id = "+arg(id), scopeCond(scope, d.schema, "m", arg))
	err := d.pool.QueryRow(ctx, d.q(`
		SELECT m.id, m.store_key, m.entry_id, m.folder_path, m.internet_message_id, m.subject, m.sender_name, m.sender_email,
			m.to_names, m.cc_names, m.received_at, m.modified_at, m.size_bytes, m.importance, m.has_attachments,
			m.attachment_names, m.body, m.body_truncated, m.fetch_error, m.bcc_names, m.bcc_addrs, m.unread, m.body_html <> '', m.recipients
		FROM {s}.message m`+where), args...).Scan(
		&m.ID, &m.StoreKey, &m.EntryID, &m.FolderPath, &m.InternetMessageID, &m.Subject, &m.SenderName, &m.SenderEmail,
		&m.ToNames, &m.CcNames, &received, &modified, &m.SizeBytes, &importance, &m.HasAttachments,
		&m.AttachmentNames, &m.Body, &m.BodyTruncated, &m.FetchError, &m.BccNames, &m.BccAddrs, &m.Unread, &m.HasHTML, &recipients)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Message{}, store.ErrNotFound
	}
	if err != nil {
		return model.Message{}, err
	}
	if received != nil {
		m.ReceivedAt = received.UTC()
	}
	if modified != nil {
		m.ModifiedAt = modified.UTC()
	}
	m.Importance = int(importance)
	m.RecipientList = model.DecodeRecipients(recipients)
	m.Own = scope.Mailboxes == nil && scope.All
	return m, nil
}

// Status describes the index: how many messages, from when to when, how big, and the last sync run. It describes the
// whole index, so it is for the scope of all mail only; any other scope is refused (store.ErrOwnerOnly).
func (d *DB) Status(ctx context.Context, scope model.Scope) (model.Status, error) {
	if !scope.All {
		return model.Status{}, store.ErrOwnerOnly
	}
	var s model.Status
	var oldest, newest *time.Time
	if err := d.pool.QueryRow(ctx, d.q(`SELECT count(*), min(received_at), max(received_at) FROM {s}.message`)).Scan(&s.Messages, &oldest, &newest); err != nil {
		return s, err
	}
	if oldest != nil {
		s.Oldest = oldest.UTC()
	}
	if newest != nil {
		s.Newest = newest.UTC()
	}
	if err := d.pool.QueryRow(ctx, `SELECT pg_total_relation_size($1::regclass)`, `"`+d.schema+`".message`).Scan(&s.DBSizeBytes); err != nil {
		return s, err
	}
	if v, err := d.ServerVersion(ctx); err == nil {
		s.ServerVersion = v
	}
	if v, _ := d.SchemaVersion(ctx); v >= 2 { // the attachment tables exist from schema version 2
		if err := d.pool.QueryRow(ctx, d.q(`SELECT count(*), coalesce(sum(size_bytes), 0) FROM {s}.attachment`)).Scan(&s.Attachments, &s.AttachmentBytes); err != nil {
			return s, err
		}
		if err := d.pool.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.message WHERE has_attachments AND attachments_done_at IS NULL AND fetch_error = ''`)).Scan(&s.AttachmentsPending); err != nil {
			return s, err
		}
		err := d.pool.QueryRow(ctx, d.q(`SELECT mailbox_key FROM {s}.mailbox`)).Scan(&s.Mailbox)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return s, err
		}
	}
	if v, _ := d.SchemaVersion(ctx); v >= 3 { // who a message is about is stored from schema version 3 on
		// the same condition as PendingRecipients: a message that could not be read has nothing to open
		if err := d.pool.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.message WHERE recipients_done_at IS NULL AND fetch_error = ''`)).Scan(&s.RecipientsPending); err != nil {
			return s, err
		}
	}
	if v, _ := d.SchemaVersion(ctx); v >= 4 { // the HTML of a message and its pictures are stored from schema version 4 on
		// the same condition as PendingContent
		if err := d.pool.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.message WHERE content_done_at IS NULL AND fetch_error = ''`)).Scan(&s.ContentPending); err != nil {
			return s, err
		}
	}
	var r model.RunRecord
	err := d.pool.QueryRow(ctx, d.q(`
		SELECT started_at, finished_at, kind, added, updated, moved, deleted, failed, note
		FROM {s}.sync_run ORDER BY id DESC LIMIT 1`)).Scan(
		&r.StartedAt, &r.FinishedAt, &r.Kind, &r.Added, &r.Updated, &r.Moved, &r.Deleted, &r.Failed, &r.Note)
	switch {
	case err == nil:
		r.StartedAt, r.FinishedAt = r.StartedAt.UTC(), r.FinishedAt.UTC()
		s.LastRun = &r
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return s, err
	}
	return s, nil
}

// Count is the number of messages inside the scope.
func (d *DB) Count(ctx context.Context, scope model.Scope) (int64, error) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where := whereOf(scopeCond(scope, d.schema, "m", arg))
	var n int64
	err := d.pool.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.message m`+where), args...).Scan(&n)
	return n, err
}

// Folders lists the folders that hold mail inside the scope with the number of those messages.
func (d *DB) Folders(ctx context.Context, scope model.Scope) ([]model.FolderCount, error) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where := whereOf(scopeCond(scope, d.schema, "m", arg))
	rows, err := d.pool.Query(ctx, d.q(`SELECT m.folder_path, count(*) FROM {s}.message m`+where+` GROUP BY m.folder_path ORDER BY m.folder_path`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.FolderCount
	for rows.Next() {
		var f model.FolderCount
		if err := rows.Scan(&f.Path, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
