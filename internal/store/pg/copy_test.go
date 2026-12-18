package pg

import (
	"context"
	"errors"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/model"
	"maillens/internal/store"
)

// The copy tests use the scratch PostgreSQL of MAILLENS_TEST_PG like the other tests: the source is the schema
// maillens_it, the target maillens_it_copy, and a third schema maillens_it_twin stands for another index of the target
// database. All three are dropped before and after.
const (
	copySchema = "maillens_it_copy"
	twinSchema = "maillens_it_twin"
)

func TestCopyOrderNamesEveryTable(t *testing.T) {
	d := openIT(t)
	tables, err := relations(context.Background(), d.pool, d.schema, "r", "p")
	if err != nil {
		t.Fatal(err)
	}
	want := append(slices.Clone(copyOrder), "schema_version")
	slices.Sort(want)
	if !slices.Equal(tables, want) {
		t.Fatalf("the tables of a migrated schema are %v, copyOrder (with schema_version) names %v: add the new table to copyOrder", tables, want)
	}
}

// openCopyTarget opens another schema of the same scratch database, dropped before and after the test.
func openCopyTarget(t *testing.T, schema string) *DB {
	t.Helper()
	d, err := OpenDSN(context.Background(), os.Getenv("MAILLENS_TEST_PG"), schema, 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	drop := func() { _, _ = d.pool.Exec(context.Background(), `DROP SCHEMA IF EXISTS `+schema+` CASCADE`) }
	drop()
	t.Cleanup(func() { drop(); d.Close() })
	return d
}

// seedCopy fills every table of the source with rows whose text needs the escapes of COPY.
func seedCopy(t *testing.T, d *DB) {
	t.Helper()
	ctx := context.Background()
	seed(t, d)
	odd := msg("E", `box\Inbox\odd`, "Tabs\tand\nlines \\ backslash \\. 中文 ✉", "line one\n\\.\nline three\twith a tab, a \\N and a \r return", day(12, 1))
	odd.SenderName, odd.SenderEmail = "Odd Sender", "odd@example.com"
	gone := msg("Z", `box\Inbox`, "Gone", "deleted below", day(12, 3)) // the newest message, deleted at the end of the seed
	if err := d.Upsert(ctx, []model.Message{odd, gone}); err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`UPDATE {s}.message SET body_html = '<p>Hello</p>', recipients = '[{"k":1,"n":"Jane Doe","a":"jane@example.com"}]',
			people = ARRAY['jane@example.com','bob@corp.example'], bcc_names = 'Hidden', bcc_addrs = ARRAY['hidden@example.com'],
			unread = true, recipients_done_at = now(), content_done_at = now(), attachments_done_at = now()
			WHERE entry_id = 'A'`,
		`INSERT INTO {s}.attachment (uid, md5, type, size_bytes) VALUES
			('0123456789abcdef0123456789abcdef.pdf', '0123456789abcdef0123456789abcdef', 'pdf', 1234),
			('fedcba9876543210fedcba9876543210.png', 'fedcba9876543210fedcba9876543210', 'png', 99)`,
		`INSERT INTO {s}.message_attachment (message_id, position, file_name, size_bytes, uid, state)
			SELECT id, 1, 'invoice_4711.pdf', 1234, '0123456789abcdef0123456789abcdef.pdf', 'saved' FROM {s}.message WHERE entry_id = 'A'`,
		`INSERT INTO {s}.message_attachment (message_id, position, file_name, size_bytes, uid, state)
			SELECT id, 2, 'skipped.exe', 10, NULL, 'skipped' FROM {s}.message WHERE entry_id = 'A'`,
		`INSERT INTO {s}.message_inline (message_id, content_id, position, file_name, size_bytes, uid, state)
			SELECT id, 'image001.png@01d', 3, 'image001.png', 99, 'fedcba9876543210fedcba9876543210.png', 'saved' FROM {s}.message WHERE entry_id = 'A'`,
		`INSERT INTO {s}.sync_run (started_at, finished_at, kind, added, note) VALUES
			(now() - interval '2 hours', now() - interval '119 minutes', 'full', 5, ''),
			(now() - interval '1 hour', now() - interval '59 minutes', 'changes', 1, 'a note with a	tab')`,
		`INSERT INTO {s}.scan_state (store_key, folder_path, watermark, item_count, indexed_count, last_full_at) VALUES
			('mailbox:test', 'box\Inbox', now() - interval '1 hour', 3, 3, now() - interval '2 hours'),
			('pst:archive', 'archive\Inbox', NULL, -1, 0, NULL)`,
		`INSERT INTO {s}.mailbox (mailbox_key) VALUES ('mailbox:test')`,
		`INSERT INTO {s}.share (message_id, grantee, shared_by, shared_at)
			SELECT min(id), '*', 'AB12C34', now() - interval '5 minutes' FROM {s}.message UNION ALL
			SELECT max(id), 'ben@example.com', 'AB12C34', now() FROM {s}.message`,
	}
	for _, s := range stmts {
		if _, err := d.pool.Exec(ctx, d.q(s)); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
	rows, err := d.pool.Query(ctx, d.q(`SELECT id FROM {s}.message ORDER BY id`))
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SaveNotices(ctx, "unread_notify", model.NoticeSent, ids[:1]); err != nil {
		t.Fatal(err)
	}
	if err := d.SaveNotices(ctx, "unread_notify", model.NoticeRead, ids[1:2]); err != nil {
		t.Fatal(err)
	}
	// the newest message goes, so that the sequence is ahead of the rows
	if err := d.Delete(ctx, ids[len(ids)-1:]); err != nil {
		t.Fatal(err)
	}
}

// tableText is every row of a table as text (with the generated search column), sorted.
func tableText(t *testing.T, d *DB, table string) []string {
	t.Helper()
	rows, err := d.pool.Query(context.Background(), `SELECT x::text FROM `+ident(d.schema, table)+` x ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sequenceState(t *testing.T, d *DB) map[string]string {
	t.Helper()
	ctx := context.Background()
	seqs, err := relations(ctx, d.pool, d.schema, "S")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, s := range seqs {
		var v string
		if err := d.pool.QueryRow(ctx, `SELECT last_value::text || '/' || is_called::text FROM `+ident(d.schema, s)).Scan(&v); err != nil {
			t.Fatal(err)
		}
		out[s] = v
	}
	return out
}

func TestCopyIndexCopiesEveryRowAndSequence(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	dst := openCopyTarget(t, copySchema)

	// a clock that moves a second at every look, so that every read of a table is told
	var mu sync.Mutex
	tick := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	copyClock = func() time.Time { mu.Lock(); defer mu.Unlock(); tick = tick.Add(time.Second); return tick }
	t.Cleanup(func() { copyClock = time.Now })
	progressed := map[string]bool{}
	opt := CopyOptions{SameDatabase: true, Hooks: []string{"unread_notify"}, ProgressEvery: time.Second,
		Progress: func(table string, n int64) { mu.Lock(); progressed[table] = true; mu.Unlock() }}
	rep, err := InspectCopy(ctx, src, dst, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Problems) > 0 || rep.Mailbox != "mailbox:test" || rep.TargetExists || rep.Messages() != 5 {
		t.Fatalf("report: %+v", rep)
	}
	var exists bool
	if err := dst.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)`, copySchema).Scan(&exists); err != nil || exists {
		t.Fatalf("the report created the target schema (exists %v, %v)", exists, err)
	}

	rep, err = CopyIndex(ctx, src, dst, opt)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Tables) != len(copyOrder) || rep.Sequences != 3 {
		t.Fatalf("copied %+v", rep)
	}
	for _, table := range copyOrder {
		a, b := tableText(t, src, table), tableText(t, dst, table)
		if len(a) == 0 {
			t.Errorf("the test has no rows in %s", table)
		}
		if !slices.Equal(a, b) {
			t.Errorf("%s differs:\nsource %v\ntarget %v", table, a, b)
		}
	}
	if v, _ := dst.SchemaVersion(ctx); v != LatestSchemaVersion() {
		t.Errorf("target version %d", v)
	}
	if a, b := sequenceState(t, src), sequenceState(t, dst); len(a) != 3 || !mapsEqual(a, b) {
		t.Errorf("sequences: source %v, target %v", a, b)
	}
	if !progressed["message"] {
		t.Errorf("no progress was told for the messages: %v", progressed)
	}

	// The copy is a working index: it is searched, and a new message gets an id after the copied ones.
	res, err := dst.Search(ctx, model.SearchParams{Query: "invoice", Sort: "date", Limit: 10, Scope: model.AllMail()})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Hits) != 2 {
		t.Errorf("search in the copy found %v", ids(res.Hits))
	}
	if err := dst.Upsert(ctx, []model.Message{msg("F", `box\Inbox`, "New", "new", day(12, 2))}); err != nil {
		t.Fatal(err)
	}
	var newID, maxSrc, lastSrc int64
	_ = dst.pool.QueryRow(ctx, dst.q(`SELECT id FROM {s}.message WHERE entry_id = 'F'`)).Scan(&newID)
	_ = src.pool.QueryRow(ctx, src.q(`SELECT max(id) FROM {s}.message`)).Scan(&maxSrc)
	_ = src.pool.QueryRow(ctx, src.q(`SELECT last_value FROM {s}.message_id_seq`)).Scan(&lastSrc)
	// the newest message of the source was deleted, so the sequence is ahead of the rows: its id is not given again
	if lastSrc <= maxSrc || newID != lastSrc+1 {
		t.Errorf("new id %d, the source's highest is %d and its sequence %d", newID, maxSrc, lastSrc)
	}
	if err := dst.BindMailbox(ctx, "mailbox:test", true); err != nil {
		t.Errorf("the copy is not bound to the mailbox of the source: %v", err)
	}

	// The source is unchanged, and a second copy into the filled target is refused.
	rep, err = CopyIndex(ctx, src, dst, opt)
	if !errors.Is(err, ErrCopyRefused) || !hasProblem(rep, "already holds") {
		t.Errorf("second copy: %v %+v", err, rep)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func hasProblem(rep *CopyReport, part string) bool {
	for _, p := range rep.Problems {
		if strings.Contains(p, part) {
			return true
		}
	}
	return false
}

func schemaExists(t *testing.T, d *DB, schema string) bool {
	t.Helper()
	var ok bool
	if err := d.pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = $1)`, schema).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}

func TestCopyIndexFillsAnEmptySchemaThatExists(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	dst := openCopyTarget(t, copySchema)
	if _, err := dst.pool.Exec(ctx, `CREATE SCHEMA `+copySchema); err != nil {
		t.Fatal(err)
	}
	rep, err := CopyIndex(ctx, src, dst, CopyOptions{SameDatabase: true})
	if err != nil || !rep.TargetExists {
		t.Fatalf("%v %+v", err, rep)
	}
	if n := len(tableText(t, dst, "message")); n != 5 {
		t.Errorf("%d messages", n)
	}
}

// The register of the database has a table mailbox too, without the store key of a mailbox: it is no index to check.
func TestCopyIndexIsNotMisledByTheRegisterOfTheDatabase(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	dropRegister(t, src)
	register(t, src, "owner@example.com", "private")
	dst := openCopyTarget(t, copySchema)
	rep, err := CopyIndex(ctx, src, dst, CopyOptions{SameDatabase: true})
	if err != nil || len(rep.Problems) != 0 {
		t.Fatalf("%v %+v", err, rep)
	}
	if n := len(tableText(t, dst, "message")); n != 5 {
		t.Errorf("%d messages", n)
	}
}

func TestCopyIndexRefuses(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	dst := openCopyTarget(t, copySchema)
	twin := openCopyTarget(t, twinSchema)
	same := CopyOptions{SameDatabase: true}

	refused := func(t *testing.T, s, d *DB, opt CopyOptions, part string) {
		t.Helper()
		rep, err := CopyIndex(ctx, s, d, opt)
		if !errors.Is(err, ErrCopyRefused) || !hasProblem(rep, part) {
			t.Fatalf("want a refusal with %q, got %v %+v", part, err, rep)
		}
	}

	t.Run("a target that holds a table", func(t *testing.T) {
		if _, err := dst.pool.Exec(ctx, `CREATE SCHEMA `+copySchema+`; CREATE TABLE `+copySchema+`.keep (x int)`); err != nil {
			t.Fatal(err)
		}
		defer dst.pool.Exec(ctx, `DROP SCHEMA `+copySchema+` CASCADE`)
		refused(t, src, dst, same, "already holds 1 table")
		if got, _ := relations(ctx, dst.pool, copySchema, "r"); !slices.Equal(got, []string{"keep"}) {
			t.Errorf("the target was changed: %v", got)
		}
	})
	t.Run("the same schema", func(t *testing.T) {
		refused(t, src, src, same, "same schema")
	})
	t.Run("a source that holds no index", func(t *testing.T) {
		none := openCopyTarget(t, "maillens_it_none")
		refused(t, none, dst, same, "holds no index")
	})
	t.Run("an older source", func(t *testing.T) {
		if _, err := src.pool.Exec(ctx, src.q(`DELETE FROM {s}.schema_version WHERE version = (SELECT max(version) FROM {s}.schema_version)`)); err != nil {
			t.Fatal(err)
		}
		defer src.pool.Exec(ctx, src.q(`INSERT INTO {s}.schema_version (version) VALUES ($1)`), LatestSchemaVersion())
		refused(t, src, dst, same, "run 'maillens migrate'")
	})
	t.Run("a newer source", func(t *testing.T) {
		if _, err := src.pool.Exec(ctx, src.q(`INSERT INTO {s}.schema_version (version) VALUES ($1)`), LatestSchemaVersion()+1); err != nil {
			t.Fatal(err)
		}
		defer src.pool.Exec(ctx, src.q(`DELETE FROM {s}.schema_version WHERE version = $1`), LatestSchemaVersion()+1)
		refused(t, src, dst, same, "newer maillens")
	})
	t.Run("a table that maillens does not know", func(t *testing.T) {
		if _, err := src.pool.Exec(ctx, src.q(`CREATE TABLE {s}.extra (x int)`)); err != nil {
			t.Fatal(err)
		}
		defer src.pool.Exec(ctx, src.q(`DROP TABLE {s}.extra`))
		refused(t, src, dst, same, `"extra"`)
	})
	t.Run("the same mailbox in another schema of the target database", func(t *testing.T) {
		if _, err := twin.pool.Exec(ctx, `CREATE SCHEMA `+twinSchema+`;
			CREATE TABLE `+twinSchema+`.schema_version (version int);
			CREATE TABLE `+twinSchema+`.mailbox (mailbox_key text);
			CREATE TABLE `+twinSchema+`.message (store_key text)`); err != nil {
			t.Fatal(err)
		}
		defer twin.pool.Exec(ctx, `DROP SCHEMA `+twinSchema+` CASCADE`)
		// another mailbox there is no reason to refuse
		if _, err := twin.pool.Exec(ctx, `INSERT INTO `+twinSchema+`.mailbox VALUES ('mailbox:somebody else')`); err != nil {
			t.Fatal(err)
		}
		rep, err := InspectCopy(ctx, src, dst, same)
		if err != nil || len(rep.Problems) > 0 {
			t.Fatalf("another mailbox: %v %+v", err, rep)
		}
		// the same one is, also when the other index is from before the binding (only its messages say whose it is)
		if _, err := twin.pool.Exec(ctx, `TRUNCATE `+twinSchema+`.mailbox; INSERT INTO `+twinSchema+`.message VALUES ('mailbox:test')`); err != nil {
			t.Fatal(err)
		}
		refused(t, src, dst, same, `in schema "`+twinSchema+`"`)
		// with two settings that name the database differently the source schema itself is looked into, too
		if _, err := twin.pool.Exec(ctx, `TRUNCATE `+twinSchema+`.message`); err != nil {
			t.Fatal(err)
		}
		refused(t, src, dst, CopyOptions{}, `in schema "`+itSchema+`"`)
	})
	t.Run("a running sync", func(t *testing.T) {
		release, err := src.Lock(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = CopyIndex(ctx, src, dst, same)
		release()
		if !errors.Is(err, store.ErrLocked) || schemaExists(t, dst, copySchema) {
			t.Fatalf("%v (target exists: %v)", err, schemaExists(t, dst, copySchema))
		}
	})
	t.Run("a running notice", func(t *testing.T) {
		release, err := src.LockNotices(ctx, "unread_notify")
		if err != nil {
			t.Fatal(err)
		}
		_, err = CopyIndex(ctx, src, dst, CopyOptions{SameDatabase: true, Hooks: []string{"unread_notify"}})
		release()
		if !errors.Is(err, store.ErrLocked) || !strings.Contains(err.Error(), "unread_notify") || schemaExists(t, dst, copySchema) {
			t.Fatalf("%v", err)
		}
	})
}

func TestCopyIndexWarnsOfARunningMaillens(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	dst := openCopyTarget(t, copySchema)
	cfg, err := pgx.ParseConfig(os.Getenv("MAILLENS_TEST_PG"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.RuntimeParams["application_name"] = "maillens"
	other, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(ctx)
	rep, err := InspectCopy(ctx, src, dst, CopyOptions{SameDatabase: true})
	if err != nil || rep.OtherConnections < 1 || len(rep.Warnings) == 0 || len(rep.Problems) > 0 {
		t.Fatalf("%v %+v", err, rep)
	}
}

// After an error in the middle of the copy the target is as it was: not even the schema is left.
func TestCopyIndexLeavesNothingAfterAnError(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	dst := openCopyTarget(t, copySchema)

	// A column that the new schema does not have, in the last table: the tables before it are copied first.
	if _, err := src.pool.Exec(ctx, src.q(`ALTER TABLE {s}.hook_notice ADD COLUMN extra int`)); err != nil {
		t.Fatal(err)
	}
	_, err := CopyIndex(ctx, src, dst, CopyOptions{SameDatabase: true})
	if _, derr := src.pool.Exec(ctx, src.q(`ALTER TABLE {s}.hook_notice DROP COLUMN extra`)); derr != nil {
		t.Fatal(derr)
	}
	if err == nil || !strings.Contains(err.Error(), "columns of table hook_notice differ") {
		t.Fatalf("%v", err)
	}
	if schemaExists(t, dst, copySchema) {
		t.Fatal("the target schema is left after a failed copy")
	}
}

// The checks of the numbers of rows cannot be reached with data: the rows are counted and copied in one snapshot. An
// event trigger of the scratch database gives the tables of the new schema triggers that lose a row.
func TestCopyIndexChecksTheRowsItWrote(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	dst := openCopyTarget(t, copySchema)

	setup := `
		CREATE FUNCTION public.maillens_it_skip_one() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.kind = 'full' THEN RETURN NULL; END IF; -- one sync run is not written
			RETURN NEW;
		END $$;
		CREATE FUNCTION public.maillens_it_lose_one() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			DELETE FROM ` + copySchema + `.sync_run WHERE kind = 'full'; -- one sync run is gone after it was written
			RETURN NULL;
		END $$;
		CREATE FUNCTION public.maillens_it_arm() RETURNS event_trigger LANGUAGE plpgsql AS $$
		DECLARE r record;
		BEGIN
			FOR r IN SELECT * FROM pg_event_trigger_ddl_commands() WHERE command_tag = 'CREATE TABLE' LOOP
				IF r.object_identity = '` + copySchema + `.sync_run' AND current_setting('maillens_it.mode', true) = 'skip' THEN
					EXECUTE 'CREATE TRIGGER skip_one BEFORE INSERT ON ` + copySchema + `.sync_run FOR EACH ROW EXECUTE FUNCTION public.maillens_it_skip_one()';
				ELSIF r.object_identity = '` + copySchema + `.scan_state' AND current_setting('maillens_it.mode', true) = 'lose' THEN
					EXECUTE 'CREATE TRIGGER lose_one AFTER INSERT ON ` + copySchema + `.scan_state FOR EACH STATEMENT EXECUTE FUNCTION public.maillens_it_lose_one()';
				END IF;
			END LOOP;
		END $$;
		CREATE EVENT TRIGGER maillens_it_arm ON ddl_command_end EXECUTE FUNCTION public.maillens_it_arm();`
	teardown := `DROP EVENT TRIGGER IF EXISTS maillens_it_arm;
		DROP FUNCTION IF EXISTS public.maillens_it_arm(); DROP FUNCTION IF EXISTS public.maillens_it_skip_one();
		DROP FUNCTION IF EXISTS public.maillens_it_lose_one()`
	_, _ = dst.pool.Exec(ctx, teardown)
	if _, err := dst.pool.Exec(ctx, setup); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = dst.pool.Exec(context.Background(), teardown) })

	for mode, want := range map[string]string{
		"skip": "copy sync_run: 1 row(s) were written and the source holds 2",
		"lose": "table sync_run holds 1 row(s) and the source 2",
	} {
		if _, err := dst.pool.Exec(ctx, `ALTER DATABASE `+pgx.Identifier{currentDB(t, dst)}.Sanitize()+` SET maillens_it.mode = '`+mode+`'`); err != nil {
			t.Fatal(err)
		}
		// the setting reaches new connections only
		fresh := openCopyTarget(t, copySchema)
		_, err := CopyIndex(ctx, src, fresh, CopyOptions{SameDatabase: true})
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", mode, err)
		}
		if schemaExists(t, fresh, copySchema) {
			t.Errorf("%s: the target schema is left", mode)
		}
	}
	if _, err := dst.pool.Exec(ctx, `ALTER DATABASE `+pgx.Identifier{currentDB(t, dst)}.Sanitize()+` RESET maillens_it.mode`); err != nil {
		t.Fatal(err)
	}
}

func currentDB(t *testing.T, d *DB) string {
	t.Helper()
	var name string
	if err := d.pool.QueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	return name
}

// A target user that may not create the schema or the tables is told before anything is done, and a schema of the target
// database that it cannot read is named as not checked.
func TestCopyIndexNeedsTheRightToCreate(t *testing.T) {
	ctx := context.Background()
	src := openIT(t)
	seedCopy(t, src)
	admin := openCopyTarget(t, copySchema)
	twin := openCopyTarget(t, twinSchema)
	const role = "maillens_it_weak"
	teardown := `DROP OWNED BY ` + role + `; DROP ROLE IF EXISTS ` + role
	_, _ = admin.pool.Exec(ctx, teardown)
	if _, err := admin.pool.Exec(ctx, `CREATE ROLE `+role+` LOGIN`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.pool.Exec(context.Background(), teardown) })
	if _, err := twin.pool.Exec(ctx, `CREATE SCHEMA `+twinSchema+`; CREATE TABLE `+twinSchema+`.schema_version (version int);
		CREATE TABLE `+twinSchema+`.mailbox (mailbox_key text)`); err != nil {
		t.Fatal(err)
	}

	u, err := url.Parse(os.Getenv("MAILLENS_TEST_PG"))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.User(role)
	weak, err := OpenDSN(ctx, u.String(), copySchema, 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer weak.Close()

	rep, err := CopyIndex(ctx, src, weak, CopyOptions{SameDatabase: true})
	if !errors.Is(err, ErrCopyRefused) || !hasProblem(rep, "may not create tables in the target database") {
		t.Fatalf("no schema: %v %+v", err, rep)
	}
	if len(rep.Warnings) == 0 || !strings.Contains(strings.Join(rep.Warnings, "\n"), `"`+twinSchema+`" of the target database could not be looked into`) {
		t.Errorf("warnings: %v", rep.Warnings)
	}
	// the right to read the tables without the right to use their schema is still no look inside (and no error)
	if _, err := twin.pool.Exec(ctx, `GRANT SELECT ON ALL TABLES IN SCHEMA `+twinSchema+` TO `+role); err != nil {
		t.Fatal(err)
	}
	rep, err = CopyIndex(ctx, src, weak, CopyOptions{SameDatabase: true})
	if !errors.Is(err, ErrCopyRefused) || !strings.Contains(strings.Join(rep.Warnings, "\n"), `"`+twinSchema+`" of the target database could not be looked into`) {
		t.Fatalf("tables without their schema: %v %+v", err, rep)
	}
	// a schema made beforehand by somebody else, without the right to create in it
	if _, err := admin.pool.Exec(ctx, `CREATE SCHEMA `+copySchema+`; GRANT USAGE ON SCHEMA `+copySchema+` TO `+role); err != nil {
		t.Fatal(err)
	}
	rep, err = CopyIndex(ctx, src, weak, CopyOptions{SameDatabase: true})
	if !errors.Is(err, ErrCopyRefused) || !hasProblem(rep, `may not create tables in the target schema "`+copySchema+`"`) {
		t.Fatalf("schema without CREATE: %v %+v", err, rep)
	}
	// with the right it works, and the user of the target owns what it made
	if _, err := admin.pool.Exec(ctx, `GRANT CREATE ON SCHEMA `+copySchema+` TO `+role); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyIndex(ctx, src, weak, CopyOptions{SameDatabase: true}); err != nil {
		t.Fatal(err)
	}
	var owner string
	if err := admin.pool.QueryRow(ctx, `SELECT tableowner FROM pg_tables WHERE schemaname = $1 AND tablename = 'message'`, copySchema).Scan(&owner); err != nil || owner != role {
		t.Errorf("owner %q %v", owner, err)
	}
}
