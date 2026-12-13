package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"maillens/internal/attach"
	"maillens/internal/config"
	"maillens/internal/logx"
	"maillens/internal/store"
	"maillens/internal/store/pg"
)

// runGC removes the attachment files that no message refers to any more. It takes the lock of the sync: a sync that saves
// an attachment must not run meanwhile.
func runGC(ctx context.Context, db *pg.DB, cfg *config.Config, opt attach.GCOptions) (attach.GCResult, error) {
	if cfg.Attachments.Dir == "" {
		return attach.GCResult{}, errors.New("attachments.dir is not set: there is no attachment folder to clean up")
	}
	dir, err := attach.Open(cfg.Attachments.Dir)
	if err != nil {
		return attach.GCResult{}, err
	}
	release, err := db.Lock(ctx)
	if err != nil {
		return attach.GCResult{}, err
	}
	defer release()
	return dir.GC(ctx, db, opt)
}

func cmdGC(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("gc", stderr)
	dry := fs.Bool("dry-run", false, "count the files that would be removed and remove nothing")
	allowMass := fs.Bool("allow-mass-delete", false, "remove many files even though the safeguard refuses (it points to messages that vanished from the index by mistake)")
	minAge := fs.Duration("min-age", -1, "leave alone the files added more recently than this, for example 48h (default: attachments.gc_min_age_hours)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	log, closer, err := logx.New(cfg.Log.Dir, cfg.Log.Level)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: log folder:", err)
		return 1
	}
	defer closer.Close()
	warnUnknown(log, cfg)
	ctx, stop := interruptContext()
	defer stop()
	db, err := pg.Open(ctx, cfg.Postgres, cfg.Search.MaxCandidates, log)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: PostgreSQL:", explainPG(err, cfg.Postgres))
		return 1
	}
	defer db.Close()
	if err := db.Migrate(ctx); err != nil {
		fmt.Fprintln(stderr, "maillens: migrate:", err)
		return 1
	}

	age := time.Duration(cfg.Attachments.GCMinAgeHours) * time.Hour
	if *minAge >= 0 {
		age = *minAge
	}
	res, err := runGC(ctx, db, cfg, attach.GCOptions{MinAge: age, DryRun: *dry, AllowMass: *allowMass})
	switch {
	case errors.Is(err, store.ErrLocked):
		fmt.Fprintln(stderr, "maillens:", err, "(a sync is working on the same database: try again when it is done)")
		return 1
	case err != nil:
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	printGC(stdout, res, *dry)
	return 0
}

func printGC(w io.Writer, r attach.GCResult, dry bool) {
	if dry {
		fmt.Fprintf(w, "dry run (nothing was removed): %s attachment file(s) are referred to by no message\n", commas(int64(r.Orphans)))
		return
	}
	fmt.Fprintf(w, "attachment folder cleaned up: %s file(s) were referred to by no message; removed %s (%s)",
		commas(int64(r.Orphans)), commas(int64(r.Removed)), humanBytes(r.Freed))
	if r.Missing > 0 {
		fmt.Fprintf(w, ", %d were not on the disk any more", r.Missing)
	}
	if r.Referenced > 0 {
		fmt.Fprintf(w, ", %d got a message meanwhile and were kept", r.Referenced)
	}
	if r.TempRemoved > 0 {
		fmt.Fprintf(w, ", %d leftover(s) of interrupted runs removed", r.TempRemoved)
	}
	fmt.Fprintln(w)
	if r.Stray > 0 {
		fmt.Fprintf(w, "WARNING: %d file(s) could not be removed from the disk (in use?) and stay there without a record\n", r.Stray)
	}
}
