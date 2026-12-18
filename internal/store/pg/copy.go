package pg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/store"
)

// copyOrder is every table of a fully migrated schema except schema_version (which the migrations of the target write),
// in the order copyindex fills them: a table comes after the tables it refers to. A migration that adds a table must add
// it here; TestCopyOrderNamesEveryTable fails until it does.
var copyOrder = []string{
	"attachment",
	"message",
	"message_attachment",
	"message_inline",
	"sync_run",
	"scan_state",
	"mailbox",
	"hook_notice",
	"share",
}

// copyClock is the clock of the progress of a copy; a test replaces it, because the clock of Windows moves in steps of up
// to 16 ms, in which a small table is copied whole.
var copyClock = time.Now

// ErrCopyRefused means the report of copyindex holds a problem, and nothing was copied.
var ErrCopyRefused = errors.New("the copy is refused")

// CopyReport is what copyindex found on both sides and, after a copy, what it copied. It holds counts, names of tables
// and schemas and the store key of the mailbox; never a subject, an address or a text of a mail.
type CopyReport struct {
	SourceVersion    int         // the schema version of the source, 0 when it has none
	Mailbox          string      // the store key of the mailbox the source belongs to; empty when it is bound to none
	Newest           *time.Time  // the newest time of delivery in the source
	LastSync         *time.Time  // the end of the last sync run of the source
	Tables           []TableCopy // in the order of copyOrder
	Sequences        int         // the sequences whose position was carried over (after a copy)
	OtherConnections int         // connections of a running maillens to the source database
	TargetServer     string      // the version of the target PostgreSQL
	TargetExists     bool        // the target schema exists already (it must then be empty)
	Problems         []string    // each one refuses the copy
	Warnings         []string    // worth reading, but they do not refuse it
}

// TableCopy is one table of the copy.
type TableCopy struct {
	Name   string
	Rows   int64         // the rows of the source (counted in the snapshot of the copy, after a copy)
	Copied int64         // the rows written into the target
	Took   time.Duration // how long the copy of the table took
}

// Messages is the number of messages of the source.
func (r *CopyReport) Messages() int64 {
	for _, t := range r.Tables {
		if t.Name == "message" {
			return t.Rows
		}
	}
	return 0
}

// CopyOptions are the options of InspectCopy and CopyIndex.
type CopyOptions struct {
	// SameDatabase says that the source and the target are the same database of the same server. The schema of the
	// source is then not looked into for the same mailbox, and the target must be another schema.
	SameDatabase bool
	// Hooks are the names of the hooks whose locks are held on the source while it is copied, together with the lock of
	// the sync, so that a running maillens neither syncs nor records a notice in the middle of the copy.
	Hooks []string
	// Progress, when not nil, is told every ProgressEvery how many bytes of a table have been copied so far.
	Progress      func(table string, bytes int64)
	ProgressEvery time.Duration
}

// InspectCopy looks at the source and the target of copyindex and says what a copy would do, and what refuses it. It
// changes nothing on either side.
func InspectCopy(ctx context.Context, src, dst *DB, opt CopyOptions) (*CopyReport, error) {
	rep := &CopyReport{}
	if err := inspectSource(ctx, src, rep); err != nil {
		return rep, err
	}
	if err := inspectTarget(ctx, src, dst, opt, rep); err != nil {
		return rep, err
	}
	return rep, nil
}

func inspectSource(ctx context.Context, src *DB, rep *CopyReport) error {
	v, err := src.SchemaVersion(ctx)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	rep.SourceVersion = v
	switch latest := LatestSchemaVersion(); {
	case v == 0:
		rep.Problems = append(rep.Problems, fmt.Sprintf("the source schema %q holds no index", src.schema))
		return nil
	case v < latest:
		rep.Problems = append(rep.Problems, fmt.Sprintf(
			"the source schema is at version %d and this program copies version %d: run 'maillens migrate' with the settings of the source first", v, latest))
		return nil
	case v > latest:
		rep.Problems = append(rep.Problems, fmt.Sprintf(
			"the source schema is at version %d, made by a newer maillens than this one (%d): copy it with that version", v, latest))
		return nil
	}

	tables, err := relations(ctx, src.pool, src.schema, "r", "p")
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	for _, t := range tables {
		if t != "schema_version" && !slices.Contains(copyOrder, t) {
			rep.Problems = append(rep.Problems, fmt.Sprintf("the source schema holds a table that maillens does not know: %q (it would not be copied)", t))
		}
	}
	for _, t := range copyOrder {
		if !slices.Contains(tables, t) {
			rep.Problems = append(rep.Problems, fmt.Sprintf("the source schema has no table %q although it is at version %d", t, v))
			continue
		}
		var n int64
		if err := src.pool.QueryRow(ctx, `SELECT count(*) FROM `+ident(src.schema, t)).Scan(&n); err != nil {
			return fmt.Errorf("source: count %s: %w", t, err)
		}
		rep.Tables = append(rep.Tables, TableCopy{Name: t, Rows: n})
	}
	if len(rep.Problems) > 0 {
		return nil
	}

	rep.Mailbox, err = boundMailbox(ctx, src.pool, src.schema)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	if rep.Mailbox == "" {
		rep.Warnings = append(rep.Warnings, "the source schema is bound to no mailbox (no primary mailbox was synced into it), so the target database cannot be checked for the same mailbox")
	}
	if err := src.pool.QueryRow(ctx, src.q(`SELECT max(received_at) FROM {s}.message`)).Scan(&rep.Newest); err != nil {
		return fmt.Errorf("source: %w", err)
	}
	if err := src.pool.QueryRow(ctx, src.q(`SELECT max(finished_at) FROM {s}.sync_run`)).Scan(&rep.LastSync); err != nil {
		return fmt.Errorf("source: %w", err)
	}
	// A maillens connects with the application name "maillens"; copyindex uses another one. Only the sessions that
	// this user may see are counted, which are the ones of the same user (or all, for a member of pg_read_all_stats).
	if err := src.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND application_name = 'maillens' AND pid <> pg_backend_pid()`).Scan(&rep.OtherConnections); err != nil {
		return fmt.Errorf("source: %w", err)
	}
	if rep.OtherConnections > 0 {
		rep.Warnings = append(rep.Warnings, fmt.Sprintf(
			"%d connection(s) of a running maillens are open on the source database: stop the maillens that writes this schema before the copy (and do not start it again with the old settings), or the mail it syncs meanwhile is missing from the copy until the next sync, and two programs read the same Outlook",
			rep.OtherConnections))
	}
	return nil
}

func inspectTarget(ctx context.Context, src, dst *DB, opt CopyOptions, rep *CopyReport) error {
	if err := dst.checkServerVersion(ctx); err != nil {
		rep.Problems = append(rep.Problems, "target: "+err.Error())
		return nil
	}
	if err := dst.pool.QueryRow(ctx, `SHOW server_version`).Scan(&rep.TargetServer); err != nil {
		return fmt.Errorf("target: %w", err)
	}
	if opt.SameDatabase && src.schema == dst.schema {
		rep.Problems = append(rep.Problems, "the source and the target are the same schema of the same database")
		return nil
	}
	exists, objects, err := schemaObjects(ctx, dst.pool, dst.schema)
	if err != nil {
		return fmt.Errorf("target: %w", err)
	}
	rep.TargetExists = exists
	if objects > 0 {
		rep.Problems = append(rep.Problems, fmt.Sprintf(
			"the target schema %q already holds %d table(s) or other object(s): copyindex only fills a new or an empty schema (choose another name, or drop the schema yourself if it is what is left of something you do not need)",
			dst.schema, objects))
	}
	var mayCreate bool
	if exists {
		err = dst.pool.QueryRow(ctx, `SELECT has_schema_privilege(current_user, $1, 'CREATE')`, dst.schema).Scan(&mayCreate)
	} else {
		err = dst.pool.QueryRow(ctx, `SELECT has_database_privilege(current_user, current_database(), 'CREATE')`).Scan(&mayCreate)
	}
	if err != nil {
		return fmt.Errorf("target: %w", err)
	}
	if !mayCreate {
		where := "in the target database (it needs the CREATE privilege on the database, or a schema made for it beforehand)"
		if exists {
			where = fmt.Sprintf("in the target schema %q (it needs the CREATE privilege on it)", dst.schema)
		}
		rep.Problems = append(rep.Problems, "the target user may not create tables "+where)
	}
	if rep.Mailbox == "" {
		return nil
	}
	// The same mailbox in another schema of the target database: most likely the source is a copy of it (a test
	// database that was refreshed from the target's), or it was copied before.
	others, err := mailboxSchemas(ctx, dst.pool)
	if err != nil {
		return fmt.Errorf("target: %w", err)
	}
	for _, s := range others {
		if s == dst.schema || (opt.SameDatabase && s == src.schema) {
			continue
		}
		// Looked up by the catalog, not by name: a name in a schema without USAGE is an error, not a "no".
		var readable bool
		if err := dst.pool.QueryRow(ctx, `SELECT has_schema_privilege(current_user, $1, 'USAGE') AND NOT EXISTS (
				SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
				WHERE n.nspname = $1 AND c.relname IN ('mailbox', 'message') AND NOT has_table_privilege(current_user, c.oid, 'SELECT'))`,
			s).Scan(&readable); err != nil {
			return fmt.Errorf("target: %w", err)
		}
		if !readable {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("the schema %q of the target database could not be looked into (no privilege), so it was not checked for the same mailbox", s))
			continue
		}
		key, err := boundMailbox(ctx, dst.pool, s)
		if err != nil {
			return fmt.Errorf("target: schema %s: %w", s, err)
		}
		if key == rep.Mailbox {
			rep.Problems = append(rep.Problems, fmt.Sprintf(
				"the target database already holds the index of this mailbox, in schema %q: the source is probably a copy of that index (a test database that was refreshed from it), or it was copied before",
				s))
		}
	}
	return nil
}

// CopyIndex copies the whole index of the source schema into the target schema, which must be new or empty: the rows of
// every table (the search column is computed again by the target), and the positions of the sequences. The target is
// created and filled in ONE transaction, so after an error it is as it was. The source is read in one snapshot, while
// the locks of its sync and of the hooks of opt are held, and is not changed. The attachment files are not copied: the
// target is meant to use the same folder.
func CopyIndex(ctx context.Context, src, dst *DB, opt CopyOptions) (*CopyReport, error) {
	rep, err := InspectCopy(ctx, src, dst, opt)
	if err != nil {
		return rep, err
	}
	if len(rep.Problems) > 0 {
		return rep, ErrCopyRefused
	}

	conn, err := src.pool.Acquire(ctx)
	if err != nil {
		return rep, fmt.Errorf("source: %w", err)
	}
	defer conn.Release()
	locks := []string{src.schema + "/sync"}
	for _, h := range opt.Hooks {
		locks = append(locks, src.schema+"/hook/"+h)
	}
	var held []string
	defer func() {
		for _, k := range held {
			_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext($1))`, k)
		}
	}()
	for _, k := range locks {
		var ok bool
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, k).Scan(&ok); err != nil {
			return rep, fmt.Errorf("source: %w", err)
		}
		if !ok {
			what := "a sync"
			if k != locks[0] {
				what = "a notice (" + strings.TrimPrefix(k, src.schema+"/hook/") + ")"
			}
			return rep, fmt.Errorf("%s of a running maillens is working on the source schema: stop that maillens and try again: %w", what, store.ErrLocked)
		}
		held = append(held, k)
	}
	stx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return rep, fmt.Errorf("source: %w", err)
	}
	defer func() { _ = stx.Rollback(context.Background()) }()

	ttx, err := dst.pool.Begin(ctx)
	if err != nil {
		return rep, fmt.Errorf("target: %w", err)
	}
	defer func() { _ = ttx.Rollback(context.Background()) }()
	// The lock of the migration first, then look again: another copy may have filled the schema since the report.
	if _, err := ttx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, dst.schema+"/migrate"); err != nil {
		return rep, fmt.Errorf("target: %w", err)
	}
	if _, objects, err := schemaObjects(ctx, ttx, dst.schema); err != nil {
		return rep, fmt.Errorf("target: %w", err)
	} else if objects > 0 {
		return rep, fmt.Errorf("target: the schema %q was filled since it was looked at: %w", dst.schema, ErrCopyRefused)
	}
	if err := dst.migrateTx(ctx, ttx); err != nil {
		return rep, fmt.Errorf("target: %w", err)
	}
	var tv int
	if err := ttx.QueryRow(ctx, dst.q(`SELECT COALESCE(max(version), 0) FROM {s}.schema_version`)).Scan(&tv); err != nil {
		return rep, fmt.Errorf("target: %w", err)
	}
	if tv != rep.SourceVersion {
		return rep, fmt.Errorf("target: the new schema is at version %d and the source at %d", tv, rep.SourceVersion)
	}

	for i := range rep.Tables {
		t := &rep.Tables[i]
		start := time.Now()
		srcCols, err := copyColumns(ctx, stx, src.schema, t.Name)
		if err != nil {
			return rep, fmt.Errorf("source: %w", err)
		}
		dstCols, err := copyColumns(ctx, ttx, dst.schema, t.Name)
		if err != nil {
			return rep, fmt.Errorf("target: %w", err)
		}
		if !sameNames(srcCols, dstCols) {
			return rep, fmt.Errorf("the columns of table %s differ between the source (%s) and the new target (%s): nothing was copied",
				t.Name, strings.Join(srcCols, ", "), strings.Join(dstCols, ", "))
		}
		if err := stx.QueryRow(ctx, `SELECT count(*) FROM `+ident(src.schema, t.Name)).Scan(&t.Rows); err != nil {
			return rep, fmt.Errorf("source: count %s: %w", t.Name, err)
		}
		var progress func(int64)
		if opt.Progress != nil {
			name := t.Name
			progress = func(n int64) { opt.Progress(name, n) }
		}
		t.Copied, err = copyTable(ctx, stx, ttx, ident(src.schema, t.Name), ident(dst.schema, t.Name), srcCols, progress, opt.ProgressEvery)
		if err != nil {
			return rep, fmt.Errorf("copy %s: %w", t.Name, err)
		}
		if t.Copied != t.Rows {
			return rep, fmt.Errorf("copy %s: %d row(s) were written and the source holds %d: nothing was copied", t.Name, t.Copied, t.Rows)
		}
		t.Took = time.Since(start)
	}

	seqs, err := relations(ctx, stx, src.schema, "S")
	if err != nil {
		return rep, fmt.Errorf("source: %w", err)
	}
	for _, s := range seqs {
		var last int64
		var called bool
		if err := stx.QueryRow(ctx, `SELECT last_value, is_called FROM `+ident(src.schema, s)).Scan(&last, &called); err != nil {
			return rep, fmt.Errorf("source: sequence %s: %w", s, err)
		}
		var found bool
		if err := ttx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, ident(dst.schema, s)).Scan(&found); err != nil {
			return rep, fmt.Errorf("target: %w", err)
		}
		if !found {
			return rep, fmt.Errorf("target: the sequence %s of the source does not exist in the new schema: nothing was copied", s)
		}
		if _, err := ttx.Exec(ctx, `SELECT setval(to_regclass($1), $2, $3)`, ident(dst.schema, s), last, called); err != nil {
			return rep, fmt.Errorf("target: sequence %s: %w", s, err)
		}
		rep.Sequences++
	}

	// Count once more on the target, inside the transaction that wrote the rows.
	for _, t := range rep.Tables {
		var n int64
		if err := ttx.QueryRow(ctx, `SELECT count(*) FROM `+ident(dst.schema, t.Name)).Scan(&n); err != nil {
			return rep, fmt.Errorf("target: count %s: %w", t.Name, err)
		}
		if n != t.Rows {
			return rep, fmt.Errorf("target: table %s holds %d row(s) and the source %d: nothing was copied", t.Name, n, t.Rows)
		}
	}
	if err := ttx.Commit(ctx); err != nil {
		return rep, fmt.Errorf("target: commit: %w", err)
	}
	dst.log.Info("index copied", "from_schema", src.schema, "to_schema", dst.schema, "messages", rep.Messages(), "sequences", rep.Sequences)
	return rep, nil
}

// copyTable streams the rows of one table from the source transaction into the target transaction with COPY, in the
// text format, and returns the number of rows the target wrote.
func copyTable(ctx context.Context, from, to pgx.Tx, fromName, toName string, cols []string, progress func(int64), every time.Duration) (int64, error) {
	list := make([]string, len(cols))
	for i, c := range cols {
		list[i] = pgx.Identifier{c}.Sanitize()
	}
	columns := strings.Join(list, ", ")
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, err := from.Conn().PgConn().CopyTo(ctx, pw, fmt.Sprintf(`COPY %s (%s) TO STDOUT`, fromName, columns))
		_ = pw.CloseWithError(err) // nil: the reader sees the end
		done <- err
	}()
	var r io.Reader = pr
	if progress != nil {
		if every <= 0 {
			every = 15 * time.Second
		}
		r = &countingReader{r: pr, every: every, last: copyClock(), report: progress}
	}
	tag, err := to.Conn().PgConn().CopyFrom(ctx, r, fmt.Sprintf(`COPY %s (%s) FROM STDIN`, toName, columns))
	if err != nil {
		_ = pr.CloseWithError(err) // the writer must not wait for a reader that is gone
		if serr := <-done; serr != nil {
			return 0, fmt.Errorf("source: %w", serr)
		}
		return 0, fmt.Errorf("target: %w", err)
	}
	if serr := <-done; serr != nil {
		return 0, fmt.Errorf("source: %w", serr)
	}
	return tag.RowsAffected(), nil
}

// countingReader tells how many bytes went through it, at most once per interval.
type countingReader struct {
	r      io.Reader
	n      atomic.Int64
	every  time.Duration
	last   time.Time
	report func(int64)
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	total := c.n.Add(int64(n))
	if now := copyClock(); now.Sub(c.last) >= c.every {
		c.last = now
		c.report(total)
	}
	return n, err
}

// querier is what a pool, a connection and a transaction have in common.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ident is the quoted name of a table or sequence of a schema: "schema"."name".
func ident(schema, name string) string { return pgx.Identifier{schema, name}.Sanitize() }

// relations returns the names of the relations of the given kinds (pg_class.relkind) in a schema.
func relations(ctx context.Context, q querier, schema string, kinds ...string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind::text = ANY($2) ORDER BY 1`, schema, kinds)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// schemaObjects says whether a schema exists and how many relations, functions and types of its own it holds. The row
// type that PostgreSQL makes for every table counts with its table, so an empty schema has none.
func schemaObjects(ctx context.Context, q querier, schema string) (exists bool, objects int, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1),
		(SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = $1)
		+ (SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = $1)
		+ (SELECT count(*) FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
			WHERE n.nspname = $1 AND t.typrelid = 0 AND t.typelem = 0)`, schema).Scan(&exists, &objects)
	return exists, objects, err
}

// mailboxSchemas returns the schemas of the database that look like an index of maillens: they have a table mailbox and
// a table schema_version.
func mailboxSchemas(ctx context.Context, q querier) ([]string, error) {
	// The register of the database (maillens_registry, 0.2.9) has tables named mailbox and schema_version too: an index is
	// told by the column mailbox_key of its table mailbox.
	rows, err := q.Query(ctx, `SELECT n.nspname FROM pg_namespace n
		WHERE EXISTS (SELECT 1 FROM pg_class c JOIN pg_attribute a ON a.attrelid = c.oid
		              WHERE c.relnamespace = n.oid AND c.relname = 'mailbox' AND c.relkind = 'r' AND a.attname = 'mailbox_key' AND NOT a.attisdropped)
		  AND EXISTS (SELECT 1 FROM pg_class c WHERE c.relnamespace = n.oid AND c.relname = 'schema_version' AND c.relkind = 'r')
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// boundMailbox returns the store key of the mailbox a schema belongs to: the one of the table mailbox, else the one of
// the primary mailbox whose messages it holds (a schema from before the binding existed, see BindMailbox), else "".
func boundMailbox(ctx context.Context, q querier, schema string) (string, error) {
	var key string
	err := q.QueryRow(ctx, `SELECT mailbox_key FROM `+ident(schema, "mailbox")).Scan(&key)
	if err == nil {
		return key, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	err = q.QueryRow(ctx, `SELECT store_key FROM `+ident(schema, "message")+` WHERE starts_with(store_key, 'mailbox:') LIMIT 1`).Scan(&key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return key, err
}

// copyColumns returns the columns of a table that COPY can write, in their order: all but the generated ones (the
// search column), which the target computes.
func copyColumns(ctx context.Context, q querier, schema, table string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT a.attname FROM pg_attribute a
		WHERE a.attrelid = to_regclass($1) AND a.attnum > 0 AND NOT a.attisdropped AND a.attgenerated = ''
		ORDER BY a.attnum`, ident(schema, table))
	if err != nil {
		return nil, err
	}
	cols, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err == nil && len(cols) == 0 {
		err = fmt.Errorf("table %s.%s has no columns to copy", schema, table)
	}
	return cols, err
}

// sameNames reports whether two lists hold the same names, in any order.
func sameNames(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}
