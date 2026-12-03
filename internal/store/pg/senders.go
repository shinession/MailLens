package pg

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
)

// ownNames is the set of names that the owner's address goes by in the index: the sender names of the messages that have
// the address. It is a with-clause that needs the address as the placeholder $1.
const ownNames = `own AS (
	SELECT DISTINCT lower(btrim(sender_name)) AS n FROM {s}.message WHERE lower(sender_email) = $1 AND btrim(sender_name) <> ''
)`

// otherNamesShown is how many of the names that are not the owner's the report lists.
const otherNamesShown = 8

// FixSenders finds the messages whose sender has no address and, with apply, gives them the address of the owner of the
// mailbox: Outlook records no sender address on most of the mail that the account sent itself, and the messages of a data
// file that Outlook no longer has open cannot be read again to fill it in.
//
// Only the messages whose sender name is one that the owner's address has in the index already are given the address; the
// others only when all is set, because a message without a sender address is not always one of the owner's (mail that was
// delivered long ago, a system message). The report says how many there are of each and lists the names that are most
// frequent among the others, so that the owner can see whether the assumption holds. The owner joins the people of a
// changed message, who may see it; the search column follows by itself.
//
// The caller holds the lock of the sync. It runs as one transaction and checks that it changed what it counted.
func (d *DB) FixSenders(ctx context.Context, owner string, apply, all bool) (model.SenderReport, error) {
	rep := model.SenderReport{ByStore: map[string]int64{}}
	owner = model.NormalizeAddress(owner)
	if !model.ValidAddress(owner) {
		return rep, fmt.Errorf("%q is not an e-mail address", owner)
	}
	mode := pgx.ReadOnly
	if apply {
		mode = pgx.ReadWrite
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: mode})
	if err != nil {
		return rep, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()

	if err := tx.QueryRow(ctx, d.q(`SELECT count(*) FROM {s}.message`)).Scan(&rep.Messages); err != nil {
		return rep, err
	}
	rows, err := tx.Query(ctx, d.q(`WITH `+ownNames+`
		SELECT store_key, count(*), count(*) FILTER (WHERE lower(btrim(sender_name)) IN (SELECT n FROM own))
		FROM {s}.message WHERE sender_email = '' GROUP BY store_key ORDER BY store_key`), owner)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var store string
		var n, own int64
		if err := rows.Scan(&store, &n, &own); err != nil {
			rows.Close()
			return rep, err
		}
		rep.ByStore[store] = n
		rep.NoAddress += n
		rep.OwnName += own
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}
	rep.OtherName = rep.NoAddress - rep.OwnName

	if rep.OtherName > 0 {
		names, err := tx.Query(ctx, d.q(`WITH `+ownNames+`
			SELECT btrim(sender_name), count(*) FROM {s}.message
			WHERE sender_email = '' AND lower(btrim(sender_name)) NOT IN (SELECT n FROM own)
			GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT `+fmt.Sprint(otherNamesShown)), owner)
		if err != nil {
			return rep, err
		}
		for names.Next() {
			var c model.NameCount
			if err := names.Scan(&c.Name, &c.N); err != nil {
				names.Close()
				return rep, err
			}
			rep.OtherNames = append(rep.OtherNames, c)
		}
		names.Close()
		if err := names.Err(); err != nil {
			return rep, err
		}
	}

	rep.Fix = rep.OwnName
	if all {
		rep.Fix = rep.NoAddress
	}
	if !apply || rep.Fix == 0 {
		return rep, nil
	}
	tag, err := tx.Exec(ctx, d.q(`WITH `+ownNames+`
		UPDATE {s}.message SET sender_email = $1,
			people = ARRAY(SELECT DISTINCT p FROM unnest(people || ARRAY[$1]::text[]) AS p ORDER BY p)
		WHERE sender_email = '' AND ($2::boolean OR lower(btrim(sender_name)) IN (SELECT n FROM own))`), owner, all)
	if err != nil {
		return rep, err
	}
	if tag.RowsAffected() != rep.Fix {
		return rep, fmt.Errorf("changed %d messages, but the report counted %d: nothing was changed", tag.RowsAffected(), rep.Fix)
	}
	if err := tx.Commit(ctx); err != nil {
		return rep, err
	}
	rep.Fixed = tag.RowsAffected()
	return rep, nil
}
