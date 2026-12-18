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
	"unicode/utf8"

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

// emailsSQL finds the employee codes behind e-mail addresses ($1, lower case): the people whose newest record holds one of
// them, newest record first. A person who changed their address is not found under the old one. It names the people for
// their photos and nothing else: whether somebody is active has no say in whom a photo belongs to.
func emailsSQL(schema, table string) (string, error) {
	if !identRe.MatchString(table) || (schema != "" && !identRe.MatchString(schema)) {
		return "", fmt.Errorf("accounts: %q.%q is not a table name", schema, table)
	}
	name := `"` + table + `"`
	if schema != "" {
		name = `"` + schema + `".` + name
	}
	return `
WITH wanted AS (
	SELECT DISTINCT upper(btrim(ee_code::text)) AS k FROM ` + name + `
	WHERE lower(btrim(COALESCE("Email"::text, ''))) = ANY($1) AND btrim(COALESCE(ee_code::text, '')) <> ''
), newest AS (
	SELECT DISTINCT ON (upper(btrim(t.ee_code::text)))
		btrim(t.ee_code::text) AS ee, lower(btrim(COALESCE(t."Email"::text, ''))) AS email, t."UpdateDate" AS updated, t."HashID" AS hash
	FROM ` + name + ` t
	WHERE upper(btrim(t.ee_code::text)) IN (SELECT k FROM wanted)
	ORDER BY upper(btrim(t.ee_code::text)), t."UpdateDate" DESC NULLS LAST, t."HashID" DESC NULLS LAST
)
SELECT email, ee FROM newest WHERE email = ANY($1) ORDER BY updated DESC NULLS LAST, hash DESC NULLS LAST`, nil
}

// tableName is the quoted name of the table, with its schema when there is one.
func tableName(schema, table string) (string, error) {
	if !identRe.MatchString(table) || (schema != "" && !identRe.MatchString(schema)) {
		return "", fmt.Errorf("accounts: %q.%q is not a table name", schema, table)
	}
	name := `"` + table + `"`
	if schema != "" {
		name = `"` + schema + `".` + name
	}
	return name, nil
}

// newestSQL is the newest record of every person (an employee code, compared as selectSQL does) as a subquery: ee, name,
// email (lower case), active, updated, hash.
func newestSQL(name, where string) string {
	return `SELECT DISTINCT ON (upper(btrim(t.ee_code::text)))
		btrim(t.ee_code::text) AS ee, btrim(COALESCE(t."Name"::text, '')) AS name, lower(btrim(COALESCE(t."Email"::text, ''))) AS email,
		lower(COALESCE(t.activated::text, '')) IN ('true', 't', '1') AS active, t."UpdateDate" AS updated, t."HashID" AS hash
	FROM ` + name + ` t
	WHERE btrim(COALESCE(t.ee_code::text, '')) <> ''` + where + `
	ORDER BY upper(btrim(t.ee_code::text)), t."UpdateDate" DESC NULLS LAST, t."HashID" DESC NULLS LAST`
}

// findSQL finds active people whose newest record has an address and whose name, address or employee code holds a text ($1,
// a LIKE pattern with ! as the escape character), at most $2 of them. It reads the whole table, which holds one record per
// change of an account: a few thousand rows.
func findSQL(schema, table string) (string, error) {
	name, err := tableName(schema, table)
	if err != nil {
		return "", err
	}
	return `SELECT ee, name, email FROM (` + newestSQL(name, "") + `) n
WHERE active AND email LIKE '_%@_%' AND (name ILIKE $1 ESCAPE '!' OR email ILIKE $1 ESCAPE '!' OR ee ILIKE $1 ESCAPE '!')
ORDER BY lower(name), email LIMIT $2`, nil
}

// byEmailsSQL finds the people whose newest record holds one of the addresses ($1, lower case), newest record first, with
// their name and whether they are active.
func byEmailsSQL(schema, table string) (string, error) {
	name, err := tableName(schema, table)
	if err != nil {
		return "", err
	}
	return `WITH wanted AS (
	SELECT DISTINCT upper(btrim(ee_code::text)) AS k FROM ` + name + `
	WHERE lower(btrim(COALESCE("Email"::text, ''))) = ANY($1) AND btrim(COALESCE(ee_code::text, '')) <> ''
)
SELECT email, ee, name, active FROM (` + newestSQL(name, ` AND upper(btrim(t.ee_code::text)) IN (SELECT k FROM wanted)`) + `) n
WHERE email = ANY($1) ORDER BY updated DESC NULLS LAST, hash DESC NULLS LAST`, nil
}

// Querier is what the reader needs from a connection or a pool.
type Querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// Reader reads accounts from the table.
type Reader struct {
	q           Querier
	sql         string
	countSQL    string
	emailsSQL   string
	findSQL     string
	byEmailsSQL string
	close       func()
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
	emails, err := emailsSQL(schema, table)
	if err != nil {
		return nil, err
	}
	find, err := findSQL(schema, table)
	if err != nil {
		return nil, err
	}
	byEmails, err := byEmailsSQL(schema, table)
	if err != nil {
		return nil, err
	}
	return &Reader{q: q, sql: sql, countSQL: count, emailsSQL: emails, findSQL: find, byEmailsSQL: byEmails}, nil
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

// maxEmailsAsked is how many addresses one question to the table may hold; a page has far fewer.
const maxEmailsAsked = 500

// NormalizeEmail is the form in which an address is looked up: without surrounding spaces, in lower case.
func NormalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// EEsByEmail returns the employee code of the person behind each of the addresses (by NormalizeEmail), for the addresses
// that somebody's newest record holds. When several people hold one, the newest record wins. At most maxEmailsAsked
// addresses are looked up; the rest are left out.
func (r *Reader) EEsByEmail(ctx context.Context, emails []string) (map[string]string, error) {
	want := make([]string, 0, len(emails))
	seen := map[string]bool{}
	for _, e := range emails {
		if e = NormalizeEmail(e); e != "" && !seen[e] && len(want) < maxEmailsAsked {
			seen[e] = true
			want = append(want, e)
		}
	}
	out := map[string]string{}
	if len(want) == 0 {
		return out, nil
	}
	rows, err := r.q.Query(ctx, r.emailsSQL, want)
	if err != nil {
		return nil, fmt.Errorf("find the people behind addresses: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var email, ee string
		if err := rows.Scan(&email, &ee); err != nil {
			return nil, fmt.Errorf("find the people behind addresses: %w", err)
		}
		if _, there := out[email]; !there && ee != "" { // the newest record comes first
			out[email] = ee
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the people behind addresses: %w", err)
	}
	return out, nil
}

// escapeLike escapes the characters that mean something in a LIKE pattern, with "!" as the escape character.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "!", "!!")
	s = strings.ReplaceAll(s, "%", "!%")
	return strings.ReplaceAll(s, "_", "!_")
}

// maxFound is the most people FindPeople returns.
const maxFound = 20

// FindPeople returns active people with an address whose name, address or employee code holds the text (case does not
// count), by name, at most limit (up to 20) of them. A text of fewer than two characters finds nobody: it would list the
// whole company.
func (r *Reader) FindPeople(ctx context.Context, text string, limit int) ([]Account, error) {
	text = strings.TrimSpace(text)
	if len([]rune(text)) < 2 || strings.ContainsRune(text, 0) || !utf8.ValidString(text) {
		return nil, nil
	}
	if limit < 1 || limit > maxFound {
		limit = maxFound
	}
	rows, err := r.q.Query(ctx, r.findSQL, "%"+escapeLike(text)+"%", limit)
	if err != nil {
		return nil, fmt.Errorf("find people: %w", err)
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a := Account{Activated: true}
		if err := rows.Scan(&a.EE, &a.Name, &a.Email); err != nil {
			return nil, fmt.Errorf("find people: %w", err)
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find people: %w", err)
	}
	return out, nil
}

// PeopleByEmail returns the person behind each of the addresses (keys are NormalizeEmail forms) whose newest record holds
// it, active or not (Activated says). When several people hold one, the newest record wins. At most maxEmailsAsked
// addresses are looked up.
func (r *Reader) PeopleByEmail(ctx context.Context, emails []string) (map[string]Account, error) {
	want := make([]string, 0, len(emails))
	seen := map[string]bool{}
	for _, e := range emails {
		if e = NormalizeEmail(e); e != "" && !seen[e] && len(want) < maxEmailsAsked {
			seen[e] = true
			want = append(want, e)
		}
	}
	out := map[string]Account{}
	if len(want) == 0 {
		return out, nil
	}
	rows, err := r.q.Query(ctx, r.byEmailsSQL, want)
	if err != nil {
		return nil, fmt.Errorf("find the people behind addresses: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a Account
		var email string
		if err := rows.Scan(&email, &a.EE, &a.Name, &a.Activated); err != nil {
			return nil, fmt.Errorf("find the people behind addresses: %w", err)
		}
		a.Email = email
		if _, there := out[email]; !there && a.EE != "" { // the newest record comes first
			out[email] = a
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find the people behind addresses: %w", err)
	}
	return out, nil
}

// Finder finds people for the page: by a text they typed, and behind addresses (the Reader is one).
type Finder interface {
	FindPeople(ctx context.Context, text string, limit int) ([]Account, error)
	PeopleByEmail(ctx context.Context, emails []string) (map[string]Account, error)
}

// FindPeople asks the source when it can find people (see Reader.FindPeople); nobody is found otherwise. Nothing is
// remembered: a person types, and the answer has to be the table.
func (d *Directory) FindPeople(ctx context.Context, text string, limit int) ([]Account, error) {
	f, ok := d.src.(Finder)
	if !ok {
		return nil, nil
	}
	return f.FindPeople(ctx, text, limit)
}

// PeopleByEmail asks the source when it can tell (see Reader.PeopleByEmail); an empty answer otherwise.
func (d *Directory) PeopleByEmail(ctx context.Context, emails []string) (map[string]Account, error) {
	f, ok := d.src.(Finder)
	if !ok {
		return map[string]Account{}, nil
	}
	return f.PeopleByEmail(ctx, emails)
}

// Source is where a Directory takes accounts from.
type Source interface {
	ByEE(ctx context.Context, ee string) (Account, bool, error)
}

// EmailSource is a Source that can also tell who is behind an address (the Reader is one).
type EmailSource interface {
	EEsByEmail(ctx context.Context, emails []string) (map[string]string, error)
}

// Directory remembers accounts for a short time, so that a request does not ask the database. A change in the table
// (a person who was deactivated, a new address) is therefore seen after at most the time to live. A failure to ask is
// an error and is not remembered: the caller must not let anybody in because the table could not be read.
type Directory struct {
	src Source
	ttl time.Duration
	now func() time.Time

	mu     sync.Mutex
	cache  map[string]entry
	people map[string]personEntry // the employee code behind an address
}

type entry struct {
	acct    Account
	ok      bool
	expires time.Time
}

type personEntry struct {
	ee      string // empty: nobody has this address
	expires time.Time
}

// personTTL is how long the code behind an address is remembered. It is only used to show a photo, so it can be long: a
// change is seen after this time at most.
const personTTL = 10 * time.Minute

const maxCached = 5000

// NewDirectory returns a Directory that remembers an answer for ttl.
func NewDirectory(src Source, ttl time.Duration) *Directory {
	return &Directory{src: src, ttl: ttl, now: time.Now, cache: map[string]entry{}, people: map[string]personEntry{}}
}

// EEsByEmail returns the employee code behind each of the addresses that somebody holds (keys are NormalizeEmail forms).
// Answers are remembered, those of "nobody" too, and only the addresses that are not remembered are asked of the table. A
// source that cannot tell is an empty answer; a failure to ask is an error and is not remembered.
func (d *Directory) EEsByEmail(ctx context.Context, emails []string) (map[string]string, error) {
	out := map[string]string{}
	es, ok := d.src.(EmailSource)
	if !ok {
		return out, nil
	}
	now := d.now()
	var ask []string
	seen := map[string]bool{}
	d.mu.Lock()
	for _, e := range emails {
		e = NormalizeEmail(e)
		if e == "" || seen[e] {
			continue
		}
		seen[e] = true
		if p, hit := d.people[e]; hit && now.Before(p.expires) {
			if p.ee != "" {
				out[e] = p.ee
			}
			continue
		}
		ask = append(ask, e)
	}
	d.mu.Unlock()
	if len(ask) == 0 {
		return out, nil
	}
	found, err := es.EEsByEmail(ctx, ask)
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.people)+len(ask) > maxCached {
		for k, p := range d.people {
			if !now.Before(p.expires) {
				delete(d.people, k)
			}
		}
		if len(d.people)+len(ask) > maxCached {
			d.people = map[string]personEntry{}
		}
	}
	for _, e := range ask {
		d.people[e] = personEntry{ee: found[e], expires: now.Add(personTTL)}
		if found[e] != "" {
			out[e] = found[e]
		}
	}
	return out, nil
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
