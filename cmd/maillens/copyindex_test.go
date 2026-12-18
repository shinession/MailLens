package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"maillens/internal/config"
	"maillens/internal/model"
	"maillens/internal/store/pg"
)

func TestCopyIndexNeedsTheSourceAndTwoFiles(t *testing.T) {
	cfg := writeConfig(t, `{}`)
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no -from":       {[]string{"copyindex", "-config", cfg}, "needs -from"},
		"the same file":  {[]string{"copyindex", "-from", cfg, "-config", cfg}, "the same file"},
		"an argument":    {[]string{"copyindex", "-from", cfg, "extra"}, "takes no arguments"},
		"a missing file": {[]string{"copyindex", "-from", cfg + ".missing", "-config", cfg}, "source:"},
	} {
		var out, errOut bytes.Buffer
		code := run(c.args, &out, &errOut)
		if code == 0 || !strings.Contains(errOut.String(), c.want) {
			t.Errorf("%s: %d %q", name, code, errOut.String())
		}
	}
}

func TestSameDatabase(t *testing.T) {
	a := config.Postgres{Host: "db.example.com", Port: 5432, Database: "maillens", Schema: "one"}
	b := a
	b.Host, b.Schema = " DB.example.com ", "two"
	if !sameDatabase(a, b) {
		t.Error("the same server and database with another schema")
	}
	for name, change := range map[string]func(*config.Postgres){
		"host":     func(p *config.Postgres) { p.Host = "other.example.com" },
		"port":     func(p *config.Postgres) { p.Port = 5433 },
		"database": func(p *config.Postgres) { p.Database = "Maillens" }, // names of databases are case sensitive
	} {
		c := a
		change(&c)
		if sameDatabase(a, c) {
			t.Errorf("another %s is the same database", name)
		}
	}
}

func TestAttachmentFolderWarning(t *testing.T) {
	with := &pg.CopyReport{Tables: []pg.TableCopy{{Name: "attachment", Rows: 3}}}
	without := &pg.CopyReport{Tables: []pg.TableCopy{{Name: "attachment", Rows: 0}}}
	cfg := func(dir string) *config.Config { return &config.Config{Attachments: config.Attachments{Dir: dir}} }
	if w := attachmentFolderWarning(cfg(`\\files\mail`), cfg(`\\FILES\mail\`), with); w != "" {
		t.Errorf("the same folder: %q", w)
	}
	if w := attachmentFolderWarning(cfg(`\\files\mail`), cfg(`D:\other`), with); !strings.Contains(w, "differs") {
		t.Errorf("another folder: %q", w)
	}
	if w := attachmentFolderWarning(cfg(`\\files\mail`), cfg(``), with); !strings.Contains(w, "no attachments.dir") {
		t.Errorf("no folder: %q", w)
	}
	if w := attachmentFolderWarning(cfg(`\\files\mail`), cfg(`D:\other`), without); w != "" {
		t.Errorf("no attachments, no warning: %q", w)
	}
}

// The command against the scratch PostgreSQL of MAILLENS_TEST_PG: the report changes nothing, -apply copies, a second
// copy is refused. It uses the schemas maillens_cmd_src and maillens_cmd_dst, dropped before and after.
func TestCopyIndexCommand(t *testing.T) {
	dsn := os.Getenv("MAILLENS_TEST_PG")
	if dsn == "" {
		t.Skip("MAILLENS_TEST_PG is not set: the PostgreSQL tests are skipped")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	pw, _ := u.User.Password()
	settings := func(schema string) string {
		return writeConfig(t, fmt.Sprintf(`{"postgres": {"host": %q, "port": %d, "database": %q, "user": %q, "password": %q, "sslmode": "disable", "schema": %q}}`,
			u.Hostname(), port, strings.TrimPrefix(u.Path, "/"), u.User.Username(), pw, schema))
	}
	ctx := context.Background()
	src, err := pg.OpenDSN(ctx, dsn, "maillens_cmd_src", 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := pg.OpenDSN(ctx, dsn, "maillens_cmd_dst", 5000, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	// cleanups run last in first out: the schemas are dropped before the connection closes
	t.Cleanup(func() { admin.Close(context.Background()) })
	drop := func() {
		_, _ = admin.Exec(context.Background(), `DROP SCHEMA IF EXISTS maillens_cmd_src CASCADE`)
		_, _ = admin.Exec(context.Background(), `DROP SCHEMA IF EXISTS maillens_cmd_dst CASCADE`)
	}
	drop()
	t.Cleanup(drop)
	if err := src.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var msgs []model.Message
	for _, e := range []string{"A", "B", "C"} {
		msgs = append(msgs, model.Message{StoreKey: "mailbox:cmd test", Meta: model.Meta{EntryID: e, FolderPath: `box\Inbox`, Subject: "secret subject " + e,
			ReceivedAt: when, ModifiedAt: when, InternetMessageID: "<" + e + "@example.com>"}, Content: model.Content{Body: "secret body"}})
	}
	if err := src.Upsert(ctx, msgs); err != nil {
		t.Fatal(err)
	}
	if err := src.BindMailbox(ctx, "mailbox:cmd test", true); err != nil {
		t.Fatal(err)
	}
	from, to := settings("maillens_cmd_src"), settings("maillens_cmd_dst")

	var out, errOut bytes.Buffer
	if code := run([]string{"copyindex", "-from", from, "-config", to}, &out, &errOut); code != 0 {
		t.Fatalf("report: %d %s %s", code, out.String(), errOut.String())
	}
	for _, want := range []string{`schema "maillens_cmd_src"`, "mailbox mailbox:cmd test", "message", "does not exist yet", "Nothing was copied", "-apply"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the report lacks %q:\n%s", want, out.String())
		}
	}
	if v, _ := dst.SchemaVersion(ctx); v != 0 {
		t.Fatalf("the report made the target (version %d)", v)
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"copyindex", "-from", from, "-config", to, "-apply"}, &out, &errOut); code != 0 {
		t.Fatalf("apply: %d %s %s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "Done in") || !strings.Contains(out.String(), "3 message(s)") {
		t.Errorf("apply said:\n%s", out.String())
	}
	if strings.Contains(out.String()+errOut.String(), "secret") {
		t.Errorf("the output holds the text of a mail:\n%s%s", out.String(), errOut.String())
	}
	if n, err := dst.Count(ctx, model.AllMail()); err != nil || n != 3 {
		t.Errorf("the target holds %d message(s) (%v)", n, err)
	}

	// the report of a refused copy says so and ends with an error, too
	out.Reset()
	errOut.Reset()
	if code := run([]string{"copyindex", "-from", from, "-config", to}, &out, &errOut); code != 1 ||
		!strings.Contains(out.String(), "REFUSED:") || !strings.Contains(out.String(), "Nothing was copied") {
		t.Errorf("report of a second copy: %d %s %s", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := run([]string{"copyindex", "-from", from, "-config", to, "-apply"}, &out, &errOut); code != 1 ||
		!strings.Contains(out.String(), "REFUSED:") || !strings.Contains(out.String(), "Nothing was copied") {
		t.Errorf("second copy: %d %s %s", code, out.String(), errOut.String())
	}
}
