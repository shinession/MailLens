package main

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"maillens/internal/config"
	"maillens/internal/hook"
	"maillens/internal/logx"
	"maillens/internal/store/pg"
)

// copyApp is the application name of the connections of copyindex, so that the connections of a running maillens
// (application name "maillens") can be told from its own.
const copyApp = "maillens-copyindex"

// cmdCopyIndex copies the whole index from the database and schema of one settings file (-from) into the database and
// schema of another (-config), for example from a test database into a production database under a new schema name.
// Without -apply nothing is changed: it only says what it found and what would refuse the copy.
func cmdCopyIndex(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("copyindex", stderr)
	from := fs.String("from", "", "the settings file whose postgres section is the source (required); -config is the target")
	apply := fs.Bool("apply", false, "copy (without it nothing is changed and only the report is shown)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "maillens: copyindex takes no arguments, only flags (got %q)\n", fs.Arg(0))
		return 2
	}
	if strings.TrimSpace(*from) == "" {
		fmt.Fprintln(stderr, "maillens: copyindex needs -from <settings file of the source>; -config is the target (default: config\\maillens.json next to the program)")
		return 2
	}
	srcCfg, err := config.Load(*from)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: source:", err)
		return 1
	}
	dstCfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: target:", err)
		return 1
	}
	if samePath(srcCfg.Path, dstCfg.Path) {
		fmt.Fprintln(stderr, "maillens: -from and -config are the same file: copy the file, change the postgres section of the copy that is the target, and pass both")
		return 2
	}
	log, closer, err := logx.New(dstCfg.Log.Dir, dstCfg.Log.Level)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: log folder:", err)
		return 1
	}
	defer closer.Close()
	warnUnknown(log, dstCfg)

	ctx, stop := interruptContext()
	defer stop()
	src, err := pg.OpenDSN(ctx, srcCfg.Postgres.DSNFor(copyApp), srcCfg.Postgres.Schema, srcCfg.Search.MaxCandidates, log)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: source PostgreSQL:", explainPG(err, srcCfg.Postgres))
		return 1
	}
	defer src.Close()
	dst, err := pg.OpenDSN(ctx, dstCfg.Postgres.DSNFor(copyApp), dstCfg.Postgres.Schema, dstCfg.Search.MaxCandidates, log)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: target PostgreSQL:", explainPG(err, dstCfg.Postgres))
		return 1
	}
	defer dst.Close()

	opt := pg.CopyOptions{
		SameDatabase: sameDatabase(srcCfg.Postgres, dstCfg.Postgres),
		Hooks:        []string{hook.UnreadNotifyName},
	}
	rep, err := pg.InspectCopy(ctx, src, dst, opt)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	attachWarn := attachmentFolderWarning(srcCfg, dstCfg, rep)
	if attachWarn != "" {
		rep.Warnings = append(rep.Warnings, attachWarn)
	}
	printCopyReport(stdout, srcCfg, dstCfg, rep)
	if len(rep.Problems) > 0 {
		fmt.Fprintln(stdout, "\nNothing was copied.")
		return 1
	}
	if !*apply {
		fmt.Fprintln(stdout, "\nNothing was copied. Stop the maillens that uses the source, then run the same command with -apply.")
		return 0
	}

	fmt.Fprintf(stdout, "\nCopying into schema %q (one transaction: after an error the target is as it was) ...\n", dstCfg.Postgres.Schema)
	start := time.Now()
	opt.ProgressEvery = 15 * time.Second
	opt.Progress = func(table string, n int64) {
		fmt.Fprintf(stdout, "  %s: %s copied so far (%s)\n", table, humanBytes(n), time.Since(start).Round(time.Second))
	}
	rep, err = pg.CopyIndex(ctx, src, dst, opt)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: copyindex:", err)
		fmt.Fprintln(stdout, "Nothing was copied.")
		return 1
	}
	for _, t := range rep.Tables {
		fmt.Fprintf(stdout, "  %-18s %12s row(s)  %s\n", t.Name, commas(t.Copied), t.Took.Round(time.Millisecond))
	}
	fmt.Fprintf(stdout, "Done in %s: %s message(s) and the positions of %d sequence(s) are in schema %q.\n",
		time.Since(start).Round(time.Second), commas(rep.Messages()), rep.Sequences, dstCfg.Postgres.Schema)
	fmt.Fprintf(stdout, "Next: start maillens with %s (and never again with %s, or the two copies drift apart and both read Outlook); 'maillens status -config %s' shows the copy.\n",
		dstCfg.Path, srcCfg.Path, dstCfg.Path)
	return 0
}

// printCopyReport shows what copyindex found: counts, names and the store key of the mailbox, never a text of a mail.
func printCopyReport(w io.Writer, srcCfg, dstCfg *config.Config, rep *pg.CopyReport) {
	fmt.Fprintf(w, "source : %s\n", describeTarget(srcCfg.Postgres))
	if rep.SourceVersion > 0 {
		fmt.Fprintf(w, "         schema version %d", rep.SourceVersion)
		if rep.Mailbox != "" {
			fmt.Fprintf(w, ", mailbox %s", rep.Mailbox)
		}
		fmt.Fprintln(w)
	}
	if rep.Newest != nil {
		fmt.Fprintf(w, "         newest mail %s", localTime(*rep.Newest))
		if rep.LastSync != nil {
			fmt.Fprintf(w, ", last sync %s", localTime(*rep.LastSync))
		}
		fmt.Fprintln(w)
	}
	for _, t := range rep.Tables {
		fmt.Fprintf(w, "         %-18s %12s row(s)\n", t.Name, commas(t.Rows))
	}
	state := "does not exist yet (it is created)"
	if rep.TargetExists {
		state = "exists"
	}
	fmt.Fprintf(w, "target : %s\n", describeTarget(dstCfg.Postgres))
	if rep.TargetServer != "" {
		fmt.Fprintf(w, "         PostgreSQL %s, the schema %s\n", rep.TargetServer, state)
	}
	for _, s := range rep.Warnings {
		fmt.Fprintln(w, "WARNING:", s)
	}
	for _, s := range rep.Problems {
		fmt.Fprintln(w, "REFUSED:", s)
	}
}

func describeTarget(p config.Postgres) string {
	return fmt.Sprintf("%s:%d database %q schema %q as user %q", p.Host, p.Port, p.Database, p.Schema, p.User)
}

// sameDatabase reports whether two settings name the same database of the same server. A host written two ways (a name
// and its address) is taken as two servers: the schema of the source is then also checked for the same mailbox, which
// can only refuse more.
func sameDatabase(a, b config.Postgres) bool {
	return strings.EqualFold(strings.TrimSpace(a.Host), strings.TrimSpace(b.Host)) && a.Port == b.Port && a.Database == b.Database
}

// attachmentFolderWarning says when the target settings point at another attachment folder than the source's: the
// files are not copied, and the copied rows name files of the source folder.
func attachmentFolderWarning(srcCfg, dstCfg *config.Config, rep *pg.CopyReport) string {
	attached := false
	for _, t := range rep.Tables {
		if t.Name == "attachment" && t.Rows > 0 {
			attached = true
		}
	}
	s, d := strings.TrimSpace(srcCfg.Attachments.Dir), strings.TrimSpace(dstCfg.Attachments.Dir)
	if !attached || samePath(s, d) {
		return ""
	}
	if d == "" {
		return "the target settings have no attachments.dir: the copied index names attachment files that it will not find (set attachments.dir to the folder of the source)"
	}
	return fmt.Sprintf("attachments.dir differs (%s in the source, %s in the target): copyindex does not copy the files, so copy the folder first or point the target at the same folder", s, d)
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	// the root of a share keeps its separator in Clean (\\server\share\), so it is taken off on both sides
	norm := func(p string) string { return strings.TrimRight(filepath.Clean(p), `\/`) }
	return strings.EqualFold(norm(a), norm(b))
}
