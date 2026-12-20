package pg

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
	"maillens/internal/store"
)

// BindMailbox makes sure that the schema belongs to one mailbox only. The first sync binds it; a schema that holds the
// messages of a mailbox (from before the binding existed) belongs to that mailbox.
func (d *DB) BindMailbox(ctx context.Context, mailboxKey string, bind bool) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, d.schema+"/mailbox"); err != nil {
		return err
	}
	var bound string
	err = tx.QueryRow(ctx, d.q(`SELECT mailbox_key FROM {s}.mailbox`)).Scan(&bound)
	switch {
	case err == nil:
		if bound != mailboxKey {
			return &store.MailboxMismatch{Bound: bound, Got: mailboxKey}
		}
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}

	var other string
	err = tx.QueryRow(ctx, d.q(`SELECT store_key FROM {s}.message WHERE starts_with(store_key, 'mailbox:') AND store_key <> $1 LIMIT 1`), mailboxKey).Scan(&other)
	switch {
	case err == nil:
		return &store.MailboxMismatch{Bound: other, Got: mailboxKey}
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	if !bind {
		return nil
	}
	if _, err := tx.Exec(ctx, d.q(`INSERT INTO {s}.mailbox (mailbox_key) VALUES ($1) ON CONFLICT DO NOTHING`), mailboxKey); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FolderCounts returns how many messages the index holds per folder path for a store.
func (d *DB) FolderCounts(ctx context.Context, storeKey string) (map[string]int, error) {
	rows, err := d.pool.Query(ctx, d.q(`SELECT folder_path, count(*) FROM {s}.message WHERE store_key = $1 GROUP BY folder_path`), storeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			return nil, err
		}
		out[p] = n
	}
	return out, rows.Err()
}

// ScanStates returns what the last scans left behind for the folders of a store, by folder path.
func (d *DB) ScanStates(ctx context.Context, storeKey string) (map[string]model.ScanState, error) {
	rows, err := d.pool.Query(ctx, d.q(`
		SELECT folder_path, watermark, item_count, indexed_count, last_full_at, item_rule
		FROM {s}.scan_state WHERE store_key = $1`), storeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.ScanState{}
	for rows.Next() {
		var s model.ScanState
		var wm, full *time.Time
		if err := rows.Scan(&s.FolderPath, &wm, &s.ItemCount, &s.IndexedCount, &full, &s.ItemRule); err != nil {
			return nil, err
		}
		if wm != nil {
			s.Watermark = wm.UTC()
		}
		if full != nil {
			s.LastFullAt = full.UTC()
		}
		out[s.FolderPath] = s
	}
	return out, rows.Err()
}

// SaveScanStates stores the states of folders in one transaction and forgets the states of the folders in forget.
func (d *DB) SaveScanStates(ctx context.Context, storeKey string, states []model.ScanState, forget []string) error {
	if len(states) == 0 && len(forget) == 0 {
		return nil
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	up := d.q(`
		INSERT INTO {s}.scan_state (store_key, folder_path, watermark, item_count, indexed_count, last_full_at, item_rule)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (store_key, folder_path) DO UPDATE SET
			watermark = EXCLUDED.watermark, item_count = EXCLUDED.item_count,
			indexed_count = EXCLUDED.indexed_count, last_full_at = EXCLUDED.last_full_at,
			item_rule = EXCLUDED.item_rule`)
	for _, s := range states {
		if _, err := tx.Exec(ctx, up, storeKey, cleanText(s.FolderPath), nullTime(s.Watermark), s.ItemCount, s.IndexedCount, nullTime(s.LastFullAt), s.ItemRule); err != nil {
			return err
		}
	}
	if len(forget) > 0 {
		if _, err := tx.Exec(ctx, d.q(`DELETE FROM {s}.scan_state WHERE store_key = $1 AND folder_path = ANY($2)`), storeKey, forget); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
