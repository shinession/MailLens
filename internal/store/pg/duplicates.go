package pg

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
)

// A mail that was copied into a .pst is in the index twice: once for the mailbox and once for the .pst, as two messages with
// two entry ids. They are the same mail when they have the same Message-ID, the same time of delivery (to the second) and
// the same subject (its first 255 characters: the bulk scan cuts there and the index may hold the whole of it). The size is
// not part of it: a copy has another size, as an item that was moved has (see moveKey in internal/engine/plan.go).
//
// Messages of the same store are never matched with each other: two items of one store with the same Message-ID are two
// items (a mail is filed in two folders on purpose as often as not). Only a second store makes a message a copy.
//
// The store that keeps the mail is the mailbox, and when the mail is not in the mailbox, the store whose message was
// indexed first. Everything in the other stores is a copy.

// completeCond says that a message (the table is aliased m) holds everything that the sync reads of it, so that a copy can
// go (or be left out) without the mail losing anything: the text was read, so were the recipients (they decide who may see
// the mail), and, unless the message is in the mailbox (Outlook still has it, and the passes of the sync will get to it),
// the layout and the attachments too. A .pst can be taken out of Outlook any day, and then nobody can read what is left.
const completeCond = `(m.fetch_error = '' AND m.recipients_done_at IS NOT NULL AND (starts_with(m.store_key, 'mailbox:') OR
	(m.content_done_at IS NOT NULL AND (NOT m.has_attachments OR m.attachments_done_at IS NOT NULL))))`

// duplicatesCTE ranks the messages that can be matched, mail by mail: rn 1 is the message that keeps the mail (keep_store
// is its store, keeper_complete tells whether it is read completely), and a message of another store is a copy.
const duplicatesCTE = `
WITH k AS (
	SELECT m.id, m.store_key, m.internet_message_id AS mid, date_trunc('second', m.received_at) AS rec,
	       left(m.subject, 255) AS subj, starts_with(m.store_key, 'mailbox:') AS live, ` + completeCond + ` AS complete
	FROM {s}.message m
	WHERE m.internet_message_id <> '' AND m.received_at IS NOT NULL
), r AS (
	SELECT id, store_key,
	       first_value(store_key) OVER w AS keep_store,
	       first_value(complete) OVER w AS keeper_complete,
	       row_number() OVER w AS rn
	FROM k
	WINDOW w AS (PARTITION BY mid, rec, subj ORDER BY (NOT live), id)
)`

// errRemovedMismatch means that the removal did not take away what the report counted. It cannot happen in the transaction
// that holds both; it is checked because a wrong number of deleted messages is not a thing to find out afterwards.
var errRemovedMismatch = errors.New("the removal took away another number of messages than the report counted: nothing was removed")

// Duplicates counts the messages that are copies of a mail that another store holds and, with apply, removes them. The
// removal is one statement in one transaction, behind these rules: only the copies of another store than the one that keeps
// the mail, only when the message that keeps it is read completely (completeCond), never a message without a Message-ID or a
// time of delivery. The messages go with their attachment records; the files stay until "maillens gc".
//
// allow sees the report before anything is removed and can refuse (a safeguard against removing a surprising number); its
// error is returned and nothing is removed. The caller holds the lock of the sync: a run that indexes mail meanwhile would
// make the report stale.
func (d *DB) Duplicates(ctx context.Context, apply bool, allow func(model.DuplicateReport) error) (model.DuplicateReport, error) {
	rep := model.DuplicateReport{RemoveBy: map[string]int64{}}
	mode := pgx.ReadOnly
	if apply {
		mode = pgx.ReadWrite
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: mode})
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if err := tx.QueryRow(ctx, d.q(`
		SELECT count(*), count(*) FILTER (WHERE internet_message_id = '' OR received_at IS NULL) FROM {s}.message`)).
		Scan(&rep.Messages, &rep.Untouched); err != nil {
		return rep, err
	}

	rows, err := tx.Query(ctx, d.q(duplicatesCTE+`
		SELECT store_key, count(*) FILTER (WHERE keeper_complete), count(*) FILTER (WHERE NOT keeper_complete)
		FROM r WHERE store_key <> keep_store GROUP BY store_key ORDER BY store_key`))
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var store string
		var drop, held int64
		if err := rows.Scan(&store, &drop, &held); err != nil {
			rows.Close()
			return rep, err
		}
		if drop > 0 {
			rep.RemoveBy[store] = drop
		}
		rep.Remove += drop
		rep.HeldBack += held
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}

	if err := tx.QueryRow(ctx, d.q(duplicatesCTE+`SELECT count(*) FROM r WHERE store_key = keep_store AND rn > 1`)).
		Scan(&rep.SameStore); err != nil {
		return rep, err
	}

	// The same Message-ID in another store, with another time or subject: what a looser match would have taken as well.
	var loose int64
	if err := tx.QueryRow(ctx, d.q(`
		WITH k AS (
			SELECT id, store_key, internet_message_id AS mid, starts_with(store_key, 'mailbox:') AS live
			FROM {s}.message WHERE internet_message_id <> ''
		), r AS (
			SELECT store_key, first_value(store_key) OVER (PARTITION BY mid ORDER BY (NOT live), id) AS keep_store FROM k
		)
		SELECT count(*) FROM r WHERE store_key <> keep_store`)).Scan(&loose); err != nil {
		return rep, err
	}
	rep.NearMisses = max(0, loose-rep.Remove-rep.HeldBack)

	// Messages without a Message-ID cannot be matched, but they are often copies as well. They are counted, so that the person
	// who sees them in the search knows that this is what is left, and are never touched.
	if err := tx.QueryRow(ctx, d.q(`
		WITH k AS (
			SELECT id, store_key, lower(sender_email) AS sender, date_trunc('second', received_at) AS rec, left(subject, 255) AS subj,
			       starts_with(store_key, 'mailbox:') AS live
			FROM {s}.message WHERE internet_message_id = '' AND received_at IS NOT NULL
		), r AS (
			SELECT store_key, first_value(store_key) OVER (PARTITION BY sender, rec, subj ORDER BY (NOT live), id) AS keep_store FROM k
		)
		SELECT count(*) FROM r WHERE store_key <> keep_store`)).Scan(&rep.Lookalikes); err != nil {
		return rep, err
	}

	if !apply || rep.Remove == 0 {
		return rep, nil
	}
	if allow != nil {
		if err := allow(rep); err != nil {
			return rep, err
		}
	}
	tag, err := tx.Exec(ctx, d.q(duplicatesCTE+`
		DELETE FROM {s}.message WHERE id IN (SELECT id FROM r WHERE store_key <> keep_store AND keeper_complete)`))
	if err != nil {
		return rep, err
	}
	if tag.RowsAffected() != rep.Remove {
		return rep, fmt.Errorf("%w (%d against %d)", errRemovedMismatch, tag.RowsAffected(), rep.Remove)
	}
	if err := tx.Commit(ctx); err != nil {
		return rep, err
	}
	rep.Removed = tag.RowsAffected()
	return rep, nil
}

// HeldElsewhere says which of the items the index holds already as a message of another store: the same Message-ID, time of
// delivery and subject, and a message that is read completely (completeCond). It returns the entry ids. An item without a
// Message-ID or a time of delivery cannot be told from another one and is never in it.
func (d *DB) HeldElsewhere(ctx context.Context, storeKey string, items []model.Meta) (map[string]bool, error) {
	out := map[string]bool{}
	sql := d.q(`
		SELECT DISTINCT t.entry_id
		FROM unnest($1::text[], $2::timestamptz[], $3::text[], $4::text[]) AS t(mid, rec, subj, entry_id)
		JOIN {s}.message m ON m.internet_message_id = t.mid
		WHERE m.internet_message_id <> '' AND m.store_key <> $5 AND m.received_at IS NOT NULL
		  AND date_trunc('second', m.received_at) = date_trunc('second', t.rec)
		  AND left(m.subject, 255) = left(t.subj, 255)
		  AND ` + completeCond)
	const batch = 1000
	var mids, subjects, entries []string
	var recs []time.Time
	flush := func() error {
		if len(entries) == 0 {
			return nil
		}
		rows, err := d.pool.Query(ctx, sql, mids, recs, subjects, entries, storeKey)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var entry string
			if err := rows.Scan(&entry); err != nil {
				return err
			}
			out[entry] = true
		}
		mids, recs, subjects, entries = mids[:0], recs[:0], subjects[:0], entries[:0]
		return rows.Err()
	}
	for _, m := range items {
		if m.InternetMessageID == "" || m.ReceivedAt.IsZero() {
			continue
		}
		mids = append(mids, cleanText(m.InternetMessageID))
		recs = append(recs, m.ReceivedAt.UTC())
		subjects = append(subjects, cleanText(m.Subject))
		entries = append(entries, m.EntryID)
		if len(entries) >= batch {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	return out, nil
}
