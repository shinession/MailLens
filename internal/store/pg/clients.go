package pg

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The client of maillens (docs/client.md) syncs the mailbox of a person through a page: it signs in once, like a
// browser, and trades the session for a token of its own, which it sends with every request. The register keeps the
// SHA-256 of each token (table client, register migration 3), never the token: somebody who reads the database cannot
// act as a client. A token has 256 random bits, so a fast hash is enough.

// ClientTokenPrefix starts every token, so that one is recognised in a log or a file it should not be in.
const ClientTokenPrefix = "mlc_"

// ClientRecord is a client that signed in.
type ClientRecord struct {
	ID      int64
	EE      string // the employee code it signed in as
	Host    string // the computer it said it runs on
	Version string // the version of maillens it said it is
	Created time.Time
	Seen    time.Time
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// WithSchema is the index of another schema of the same database, on the same connections. It is never closed: the
// connections belong to d.
func (d *DB) WithSchema(schema string) (*DB, error) {
	if !identRe.MatchString(schema) {
		return nil, fmt.Errorf("%q is not a schema name", schema)
	}
	return &DB{pool: d.pool, schema: schema, maxCandidates: d.maxCandidates, log: d.log}, nil
}

// IssueClientToken records the sign-in of a client for the employee code and returns its token, which exists nowhere
// else: the client keeps it. The register is brought up to date first.
func (d *DB) IssueClientToken(ctx context.Context, ee, host, version string) (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	token := ClientTokenPrefix + base64.RawURLEncoding.EncodeToString(raw[:])
	reg := &DB{pool: d.pool, schema: RegistrySchema, log: d.log}
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if err := d.migrateRegistry(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, reg.q(`INSERT INTO {s}.client (token_hash, ee, host, version) VALUES ($1, $2, $3, $4)`),
			tokenHash(token), strings.TrimSpace(ee), clip(host, 100), clip(version, 40))
		return err
	})
	if err != nil {
		return "", err
	}
	return token, nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// ClientOfToken finds the client of a token: one that was not taken back and was used within maxIdle. ok is false for
// any other token, and when the register has no table of clients.
func (d *DB) ClientOfToken(ctx context.Context, token string, maxIdle time.Duration) (ClientRecord, bool, error) {
	if !strings.HasPrefix(token, ClientTokenPrefix) || len(token) > 100 {
		return ClientRecord{}, false, nil
	}
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, ident(RegistrySchema, "client")).Scan(&exists); err != nil {
		return ClientRecord{}, false, err
	}
	if !exists {
		return ClientRecord{}, false, nil
	}
	reg := &DB{pool: d.pool, schema: RegistrySchema, log: d.log}
	var c ClientRecord
	err := d.pool.QueryRow(ctx, reg.q(`SELECT id, ee, host, version, created_at, seen_at FROM {s}.client
		WHERE token_hash = $1 AND revoked_at IS NULL AND seen_at > now() - make_interval(secs => $2)`),
		tokenHash(token), maxIdle.Seconds()).Scan(&c.ID, &c.EE, &c.Host, &c.Version, &c.Created, &c.Seen)
	if errors.Is(err, pgx.ErrNoRows) {
		return ClientRecord{}, false, nil
	}
	if err != nil {
		return ClientRecord{}, false, err
	}
	c.Created, c.Seen = c.Created.UTC(), c.Seen.UTC()
	return c, true, nil
}

// TouchClient says that the client was used now, from the computer and the version it names.
func (d *DB) TouchClient(ctx context.Context, id int64, host, version string) error {
	reg := &DB{pool: d.pool, schema: RegistrySchema, log: d.log}
	_, err := d.pool.Exec(ctx, reg.q(`UPDATE {s}.client SET seen_at = now(), host = $2, version = $3 WHERE id = $1`), id, clip(host, 100), clip(version, 40))
	return err
}

// RevokeClient takes the sign-in of a client back (the client signs out). A token that is not there is not an error.
func (d *DB) RevokeClient(ctx context.Context, id int64) error {
	reg := &DB{pool: d.pool, schema: RegistrySchema, log: d.log}
	_, err := d.pool.Exec(ctx, reg.q(`UPDATE {s}.client SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL`), id)
	return err
}

// ClientsOf lists the clients of an employee code that may still be used, the most recently seen first.
func (d *DB) ClientsOf(ctx context.Context, ee string, maxIdle time.Duration) ([]ClientRecord, error) {
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, ident(RegistrySchema, "client")).Scan(&exists); err != nil || !exists {
		return nil, err
	}
	reg := &DB{pool: d.pool, schema: RegistrySchema, log: d.log}
	rows, err := d.pool.Query(ctx, reg.q(`SELECT id, ee, host, version, created_at, seen_at FROM {s}.client
		WHERE lower(ee) = lower($1) AND revoked_at IS NULL AND seen_at > now() - make_interval(secs => $2) ORDER BY seen_at DESC`), strings.TrimSpace(ee), maxIdle.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ClientRecord, error) {
		var c ClientRecord
		err := r.Scan(&c.ID, &c.EE, &c.Host, &c.Version, &c.Created, &c.Seen)
		c.Created, c.Seen = c.Created.UTC(), c.Seen.UTC()
		return c, err
	})
}
