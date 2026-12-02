// Package accounts reads the accounts of the Dash application: the table T_USER_ALL, read only. A person is an employee
// code, and the newest record of a person is the account (older records stay as the history). The program never writes
// to the table and never reads its password column: passwords are checked by the Dash application (internal/dashapi).
package accounts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"maillens/internal/config"
)

// Account is the newest record of one person.
type Account struct {
	EE        string // the employee code
	Name      string
	Email     string // as stored, without surrounding spaces; empty when the record has none
	Activated bool
}

// SameEmail compares two e-mail addresses the way mail does: case and surrounding spaces do not count. Empty never
// matches.
func SameEmail(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	return a != "" && a == b
}

// identRe is an identifier of the table or its schema. The settings are checked against it too; the name is quoted in
// the statement, and a name without a quote cannot leave the quotes.
var identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)

// selectSQL takes the newest record of one employee code. A code is compared the way the Dash application compares it:
// case and surrounding spaces do not count. Only what the program needs is read ("HashID", which is unique, only breaks
// a tie of two records of the same time, so that the answer is always the same one).
func selectSQL(schema, table string) (string, error) {
	if !identRe.MatchString(table) || (schema != "" && !identRe.MatchString(schema)) {
		return "", fmt.Errorf("accounts: %q.%q is not a table name", schema, table)
	}
	name := `"` + table + `"`
	if schema != "" {
		name = `"` + schema + `".` + name
	}
	return `
SELECT btrim(COALESCE(ee_code::text, '')), COALESCE("Name"::text, ''), COALESCE("Email"::text, ''), lower(COALESCE(activated::text, ''))
FROM ` + name + `
WHERE upper(btrim(ee_code::text)) = upper(btrim($1))
ORDER BY "UpdateDate" DESC NULLS LAST, "HashID" DESC NULLS LAST
LIMIT 1`, nil
}

// countSQL counts the people whose newest record is active and holds a given address. It reads the whole table once, so it
// is for "maillens check" and not for a request.
func countSQL(schema, table string) (string, error) {
	if !identRe.MatchString(table) || (schema != "" && !identRe.MatchString(schema)) {
		return "", fmt.Errorf("accounts: %q.%q is not a table name", schema, table)
	}
	name := `"` + table + `"`
	if schema != "" {
		name = `"` + schema + `".` + name
	}
	return `
SELECT count(*) FROM (
	SELECT DISTINCT ON (upper(btrim(ee_code::text)))
		lower(btrim(COALESCE("Email"::text, ''))) AS email, lower(COALESCE(activated::text, '')) AS activated
	FROM ` + name + `
	WHERE btrim(COALESCE(ee_code::text, '')) <> ''
	ORDER BY upper(btrim(ee_code::text)), "UpdateDate" DESC NULLS LAST, "HashID" DESC NULLS LAST
) newest
WHERE email = lower(btrim($1)) AND activated IN ('true', 't', '1')`, nil
}

// Querier is what the reader needs from a connection or a pool.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Reader reads accounts from the table.
type Reader struct {
	q        Querier
	sql      string
	countSQL string
	close    func()
}

// NewReader returns a Reader on a connection or pool that is already open (the tests use it).
func NewReader(q Querier, schema, table string) (*Reader, error) {
	sql, err := selectSQL(schema, table)
	if err != nil {
		return nil, err
	}
	count, err := countSQL(schema, table)
	if err != nil {
		return nil, err
	}
	return &Reader{q: q, sql: sql, countSQL: count}, nil
}

// Open connects to the account database with the settings. The whole target goes into one connection string, which is
// parsed as it is (a host or port patched into a parsed configuration leaves the fallbacks of the driver on the
// defaults).
func Open(ctx context.Context, cfg config.Users, log *slog.Logger) (*Reader, error) {
	pc, err := pgxpool.ParseConfig(cfg.DSN())
	if err != nil {
		return nil, scrub(err, cfg.Password)
	}
	pc.MaxConns = 4
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, scrub(err, cfg.Password)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, scrub(err, cfg.Password)
	}
	r, err := NewReader(pool, cfg.Schema, cfg.Table)
	if err != nil {
		pool.Close()
		return nil, err
	}
	r.close = pool.Close
	if log != nil {
		log.Info("the account database is reachable", "host", cfg.Host, "port", cfg.Port, "database", cfg.Database)
	}
	return r, nil
}

// Close releases the connections.
func (r *Reader) Close() {
	if r != nil && r.close != nil {
		r.close()
	}
}

// ByEE returns the account of an employee code. ok is false when the table has no record of it.
func (r *Reader) ByEE(ctx context.Context, ee string) (Account, bool, error) {
	ee = strings.TrimSpace(ee)
	if ee == "" {
		return Account{}, false, nil
	}
	var a Account
	var activated string
	err := r.q.QueryRow(ctx, r.sql, ee).Scan(&a.EE, &a.Name, &a.Email, &activated)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, false, nil
	}
	if err != nil {
		return Account{}, false, fmt.Errorf("read the account: %w", err)
	}
	a.Email = strings.TrimSpace(a.Email)
	a.Activated = activated == "true" || activated == "t" || activated == "1"
	return a, true, nil
}

// scrub keeps the driver error but never shows the password of the connection, written as it is and written the way
// the connection string holds it (percent-encoded), which is how a parse error may quote it.
func scrub(err error, password string) error {
	if password == "" {
		return err
	}
	forms := []string{password, url.QueryEscape(password), url.PathEscape(password), strings.TrimPrefix(url.UserPassword("x", password).String(), "x:")}
	slices.SortStableFunc(forms, func(a, b string) int { return len(b) - len(a) }) // the longest first: "100%" is a part of "100%25"
	var pairs []string
	seen := map[string]bool{}
	for _, f := range forms {
		if f != "" && !seen[f] {
			seen[f] = true
			pairs = append(pairs, f, "***")
		}
	}
	return &scrubbed{msg: strings.NewReplacer(pairs...).Replace(err.Error()), err: err}
}

type scrubbed struct {
	msg string
	err error
}

func (e *scrubbed) Error() string { return e.msg }
func (e *scrubbed) Unwrap() error { return e.err }

// ActiveWithEmail says how many people have this e-mail address in their newest record, which is active. The owner of
// the mailbox is such a person. An empty address matches nobody.
func (r *Reader) ActiveWithEmail(ctx context.Context, email string) (int, error) {
	if strings.TrimSpace(email) == "" {
		return 0, nil
	}
	var n int
	if err := r.q.QueryRow(ctx, r.countSQL, email).Scan(&n); err != nil {
		return 0, fmt.Errorf("count the accounts of an address: %w", err)
	}
	return n, nil
}

// Source is where a Directory takes accounts from.
type Source interface {
	ByEE(ctx context.Context, ee string) (Account, bool, error)
}

// Directory remembers accounts for a short time, so that a request does not ask the database. A change in the table
// (a person who was deactivated, a new address) is therefore seen after at most the time to live. A failure to ask is
// an error and is not remembered: the caller must not let anybody in because the table could not be read.
type Directory struct {
	src Source
	ttl time.Duration
	now func() time.Time

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	acct    Account
	ok      bool
	expires time.Time
}

const maxCached = 5000

// NewDirectory returns a Directory that remembers an answer for ttl.
func NewDirectory(src Source, ttl time.Duration) *Directory {
	return &Directory{src: src, ttl: ttl, now: time.Now, cache: map[string]entry{}}
}

func key(ee string) string { return strings.ToUpper(strings.TrimSpace(ee)) }

// Lookup returns the account of an employee code; ok is false for a code the table does not know.
func (d *Directory) Lookup(ctx context.Context, ee string) (Account, bool, error) {
	k := key(ee)
	if k == "" {
		return Account{}, false, nil
	}
	now := d.now()
	d.mu.Lock()
	if e, hit := d.cache[k]; hit && now.Before(e.expires) {
		d.mu.Unlock()
		return e.acct, e.ok, nil
	}
	d.mu.Unlock()

	acct, ok, err := d.src.ByEE(ctx, ee)
	if err != nil {
		return Account{}, false, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.cache) >= maxCached {
		for k2, e := range d.cache {
			if !now.Before(e.expires) {
				delete(d.cache, k2)
			}
		}
		if len(d.cache) >= maxCached { // a flood of different codes: forget everything rather than grow
			d.cache = map[string]entry{}
		}
	}
	d.cache[k] = entry{acct: acct, ok: ok, expires: now.Add(d.ttl)}
	return acct, ok, nil
}

// Forget drops what is remembered about a code (a sign-out, and the tests).
func (d *Directory) Forget(ee string) {
	d.mu.Lock()
	delete(d.cache, key(ee))
	d.mu.Unlock()
}
