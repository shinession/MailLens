package pg

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
)

// A mail can be in the index more than once, as messages with their own entry ids. Two ways were seen. A mail that was copied
// into a .pst is in the mailbox and in the .pst. A mail that its sender sent to a group that the sender belongs to is in
// Sent Items and, delivered, in another folder of the same mailbox (measured against a real mailbox: 10 such mails among
// 2,228, the delivered copy 0 to 81 seconds after the sent one, always with another size and always with the same text).
//
// They are the same mail when they have the same Message-ID, the same subject (its first 255 characters: the bulk scan cuts
// there and the index may hold the whole of it) and the same text. The text is what makes the Message-ID safe to trust: a
// sender that reuses a Message-ID for different mails does not get them merged. The size is not part of it, as a copy has
// another size (see moveKey in internal/engine/plan.go), and neither is the time of delivery: a delivered copy comes later
// than the sent one, and a message that could not be read (it has no text to compare) never takes part.
//
// One message keeps the mail: the one in the mailbox, else the one that arrived first (to the second), else the one that was
// indexed first (the lowest id). Every other message of the mail is a copy, in another store or in the same one.

// completeCond says that a message (the table is aliased m) holds everything that the sync reads of it, so that a copy can
// go (or be left out) without the mail losing anything: the text was read, so were the recipients (they decide who may see
// the mail), and, unless the message is in the mailbox (Outlook still has it, and the passes of the sync will get to it),
// the layout and the attachments too. A .pst can be taken out of Outlook any day, and then nobody can read what is left.
const completeCond = `(m.fetch_error = '' AND m.recipients_done_at IS NOT NULL AND (starts_with(m.store_key, 'mailbox:') OR
	(m.content_done_at IS NOT NULL AND (NOT m.has_attachments OR m.attachments_done_at IS NOT NULL))))`

// duplicatesCTE ranks the messages that can be matched, mail by mail: rn 1 is the message that keeps the mail (keep_id is its
// id, keep_store its store, keeper_complete tells whether it is read completely), and every other message of the mail is a
// copy. Only a Message-ID that two messages have is looked at, so that the text is compared for those alone.
const duplicatesCTE = `
WITH multi AS (
	SELECT internet_message_id AS mid FROM {s}.message
	WHERE internet_message_id <> '' AND received_at IS NOT NULL AND fetch_error = ''
	GROUP BY internet_message_id HAVING count(*) > 1
), k AS (
	SELECT m.id, m.store_key, m.internet_message_id AS mid, left(m.subject, 255) AS subj, md5(m.body) AS bh,
	       date_trunc('second', m.received_at) AS rec, starts_with(m.store_key, 'mailbox:') AS live, ` + completeCond + ` AS complete
	FROM {s}.message m JOIN multi ON multi.mid = m.internet_message_id
	WHERE m.received_at IS NOT NULL AND m.fetch_error = ''
), r AS (
	SELECT id, store_key,
	       first_value(id) OVER w AS keep_id,
	       first_value(store_key) OVER w AS keep_store,
	       first_value(complete) OVER w AS keeper_complete,
	       row_number() OVER w AS rn
	FROM k
	WINDOW w AS (PARTITION BY mid, subj, bh ORDER BY (NOT live), rec, id)
)`

// errRemovedMismatch means that the removal did not take away what the report counted. It cannot happen in the transaction
// that holds both; it is checked because a wrong number of deleted messages is not a thing to find out afterwards.
var errRemovedMismatch = errors.New("the removal took away another number of messages than the report counted: nothing was removed")

// Duplicates counts the messages that are copies of a mail that another message holds and, with apply, removes them. The
// removal is one transaction, behind these rules: only the messages that are not the one that keeps the mail, only when that
// message is read completely (completeCond), never a message without a Message-ID, a time of delivery or a text that could be
// read. The people of a copy join the people of the message that keeps the mail first, so that nobody who could see the mail
// loses it (a copy in Sent Items has the Bcc list, a delivered copy has not). The messages go with their attachment records;
// the files stay until "maillens gc".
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
		SELECT count(*), count(*) FILTER (WHERE internet_message_id = '' OR received_at IS NULL OR fetch_error <> '') FROM {s}.message`)).
		Scan(&rep.Messages, &rep.Untouched); err != nil {
		return rep, err
	}

	rows, err := tx.Query(ctx, d.q(duplicatesCTE+`
		SELECT store_key, count(*) FILTER (WHERE keeper_complete),
		       count(*) FILTER (WHERE keeper_complete AND store_key = keep_store),
		       count(*) FILTER (WHERE NOT keeper_complete)
		FROM r WHERE rn > 1 GROUP BY store_key ORDER BY store_key`))
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var store string
		var drop, dropSame, held int64
		if err := rows.Scan(&store, &drop, &dropSame, &held); err != nil {
			rows.Close()
			return rep, err
		}
		if drop > 0 {
			rep.RemoveBy[store] = drop
		}
		rep.Remove += drop
		rep.RemoveSame += dropSame
		rep.HeldBack += held
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}

	// A Message-ID that more than one mail has, by the subject or the text: a sender that reuses a Message-ID does that. They are
	// not the same mail, so they are counted and never touched. One for every mail beyond the first of a Message-ID.
	if err := tx.QueryRow(ctx, d.q(duplicatesCTE+`
		SELECT count(DISTINCT (mid, subj, bh)) - count(DISTINCT mid) FROM k`)).Scan(&rep.NearMisses); err != nil {
		return rep, err
	}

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
	// Who could see a copy keeps seeing the mail: the people of the copies join the people of the message that keeps it.
	if _, err := tx.Exec(ctx, d.q(duplicatesCTE+`, gone AS (
			SELECT id, keep_id FROM r WHERE rn > 1 AND keeper_complete
		), extra AS (
			SELECT g.keep_id, array_agg(DISTINCT p) AS people
			FROM gone g JOIN {s}.message c ON c.id = g.id CROSS JOIN LATERAL unnest(c.people) AS p
			GROUP BY g.keep_id
		)
		UPDATE {s}.message keeper SET people = ARRAY(SELECT DISTINCT x FROM unnest(keeper.people || extra.people) AS x ORDER BY x)
		FROM extra WHERE keeper.id = extra.keep_id AND NOT (keeper.people @> extra.people)`)); err != nil {
		return rep, err
	}
	// And whom the owner shared a copy with keeps it shared: the shares of the copies move to the message that keeps the mail.
	if _, err := tx.Exec(ctx, d.q(duplicatesCTE+`
		INSERT INTO {s}.share (message_id, grantee, shared_by, shared_at)
		SELECT DISTINCT ON (r.keep_id, s.grantee) r.keep_id, s.grantee, s.shared_by, s.shared_at
		FROM r JOIN {s}.share s ON s.message_id = r.id
		WHERE r.rn > 1 AND r.keeper_complete
		ORDER BY r.keep_id, s.grantee, s.shared_at
		ON CONFLICT (message_id, grantee) DO NOTHING`)); err != nil {
		return rep, err
	}
	tag, err := tx.Exec(ctx, d.q(duplicatesCTE+`
		DELETE FROM {s}.message WHERE id IN (SELECT id FROM r WHERE rn > 1 AND keeper_complete)`))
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

// HeldAsTwin says which of the items the index holds already as the same mail in a message that ranks before them (see
// store.Writer): the same Message-ID and subject, the same text when the item carries it, a message that is read completely
// (completeCond), and, in the order of duplicatesCTE (the mailbox, then the one that arrived first, then the one indexed
// first), a message that comes before the item. A message that is stored comes before an item of the same rank, because it
// has the lower id. The item itself is never its own twin.
func (d *DB) HeldAsTwin(ctx context.Context, storeKey string, items []model.Twin) (map[string]bool, error) {
	out := map[string]bool{}
	sql := d.q(`
		SELECT DISTINCT t.entry_id
		FROM unnest($1::text[], $2::timestamptz[], $3::text[], $4::text[], $5::boolean[], $6::text[]) AS t(mid, rec, subj, body, with_body, entry_id)
		JOIN {s}.message m ON m.internet_message_id = t.mid
		WHERE m.internet_message_id <> '' AND m.received_at IS NOT NULL
		  AND NOT (m.store_key = $7 AND m.entry_id = t.entry_id)
		  AND left(m.subject, 255) = left(t.subj, 255)
		  AND (NOT t.with_body OR m.body = t.body)
		  AND (NOT starts_with(m.store_key, 'mailbox:'), date_trunc('second', m.received_at)) <= ($8::boolean, date_trunc('second', t.rec))
		  AND ` + completeCond)
	notLive := !strings.HasPrefix(storeKey, "mailbox:")

	// The texts can be large: a batch ends at a number of items or at a size, whichever comes first.
	const batch, batchBytes = 1000, 8 << 20
	var mids, subjects, bodies, entries []string
	var recs []time.Time
	var withBody []bool
	size := 0
	flush := func() error {
		if len(entries) == 0 {
			return nil
		}
		rows, err := d.pool.Query(ctx, sql, mids, recs, subjects, bodies, withBody, entries, storeKey, notLive)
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
		mids, recs, subjects, bodies, withBody, entries, size = mids[:0], recs[:0], subjects[:0], bodies[:0], withBody[:0], entries[:0], 0
		return rows.Err()
	}
	for _, it := range items {
		if it.InternetMessageID == "" || it.ReceivedAt.IsZero() {
			continue
		}
		body := ""
		if it.WithBody {
			body = cleanText(it.Body)
		}
		mids = append(mids, cleanText(it.InternetMessageID))
		recs = append(recs, it.ReceivedAt.UTC())
		subjects = append(subjects, cleanText(it.Subject))
		bodies = append(bodies, body)
		withBody = append(withBody, it.WithBody)
		entries = append(entries, it.EntryID)
		size += len(body)
		if len(entries) >= batch || size >= batchBytes {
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
