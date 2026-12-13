package main

import (
	"errors"
	"fmt"
	"io"
	"sort"

	"maillens/internal/config"
	"maillens/internal/engine"
	"maillens/internal/logx"
	"maillens/internal/model"
	"maillens/internal/store"
	"maillens/internal/store/pg"
)

// cmdDedupe finds the messages that are copies of a mail that another message holds (a mail that was backed up into a .pst is
// in the index twice, and so is a mail that was delivered to its own sender) and, with -apply, removes them. Without -apply
// nothing is changed: it only says what it would remove.
func cmdDedupe(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("dedupe", stderr)
	apply := fs.Bool("apply", false, "remove the copies (without it nothing is changed and only the numbers are shown)")
	allowMass := fs.Bool("allow-mass-delete", false, "remove the copies even though the safeguard refuses (sync.mass_delete_percent and sync.mass_delete_min)")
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

	if *apply {
		// A sync that indexes mail meanwhile would make the numbers stale, and a removal must not run beside one.
		release, err := db.Lock(ctx)
		if errors.Is(err, store.ErrLocked) {
			fmt.Fprintln(stderr, "maillens:", err, "(a sync is working on the same database: try again when it is done)")
			return 1
		} else if err != nil {
			fmt.Fprintln(stderr, "maillens:", err)
			return 1
		}
		defer release()
	}

	rep, err := db.Duplicates(ctx, *apply, massGuard(cfg, *allowMass))
	if err == nil || rep.Messages > 0 { // a report of nothing is not what a failed query has to say
		printDuplicates(stdout, rep, *apply, cfg)
	}
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	if rep.Removed > 0 {
		log.Info("copies of mail that another message holds were removed from the index", "removed", rep.Removed, "same_store", rep.RemoveSame,
			"stored_before", rep.Messages, "held_back", rep.HeldBack)
	}
	return 0
}

// massGuard is the safeguard of a removal that is not a sync: the same numbers as the one against a missing store
// (sync.mass_delete_percent and sync.mass_delete_min), because a surprising count of copies points to the same mistake.
func massGuard(cfg *config.Config, allow bool) func(model.DuplicateReport) error {
	return func(r model.DuplicateReport) error {
		if !allow && engine.MassDelete(int(r.Remove), int(r.Messages), cfg.Sync.MassDeletePercent, cfg.Sync.MassDeleteMin) {
			return fmt.Errorf("refusing to remove %s of the %s messages in the index: that is more than sync.mass_delete_min (%s) and sync.mass_delete_percent (%d%%). "+
				"Look at the numbers without -apply first; if the removal is intended, run: maillens dedupe -apply -allow-mass-delete",
				commas(r.Remove), commas(r.Messages), commas(int64(cfg.Sync.MassDeleteMin)), cfg.Sync.MassDeletePercent)
		}
		return nil
	}
}

func printDuplicates(w io.Writer, r model.DuplicateReport, applied bool, cfg *config.Config) {
	row := func(n int64, what string) { fmt.Fprintf(w, "%14s  %s\n", commas(n), what) }
	row(r.Messages, "messages in the index")
	row(r.Untouched, "have no Message-ID, no time of delivery or no text (the read failed): they cannot be matched and are never touched")
	row(r.Remove, "copies of a mail that another message holds: the same Message-ID, subject and text")
	stores := make([]string, 0, len(r.RemoveBy))
	for k := range r.RemoveBy {
		stores = append(stores, k)
	}
	sort.Strings(stores)
	for _, k := range stores {
		fmt.Fprintf(w, "%14s    in %s\n", commas(r.RemoveBy[k]), k)
	}
	row(r.RemoveSame, "of them are in the store of the message that keeps the mail: it was delivered twice (a mail that you sent to a group that you belong to is in Sent Items and in the folder that it was delivered to)")
	row(r.HeldBack, "more copies stay for now: the message that keeps the mail is not read completely yet (run maillens sync until it is)")
	row(r.NearMisses, "mails share the Message-ID of another mail (another subject or text: a sender that reuses a Message-ID): left alone")
	row(r.Lookalikes, "have no Message-ID but the sender, time and subject of a message in another store: left alone")
	fmt.Fprintln(w, "One message keeps a mail: the one in the mailbox, else the one that arrived first (in Sent Items, that is the copy you sent), else the one")
	fmt.Fprintln(w, "that was indexed first. The same mail means the same Message-ID, subject and text. A copy goes only when the message that keeps the mail")
	fmt.Fprintln(w, "has been read completely. The people of a copy are added to the people of the message that stays, so that nobody loses sight of the mail.")

	switch {
	case applied && r.Removed > 0:
		fmt.Fprintf(w, "removed %s copies; the index holds %s messages. The attachment files that only these copies used go with maillens gc (serve does that every day).\n",
			commas(r.Removed), commas(r.Messages-r.Removed))
	case applied && r.Remove > 0:
		fmt.Fprintln(w, "nothing was removed")
	case r.Remove == 0:
		fmt.Fprintln(w, "nothing to remove")
	default:
		fmt.Fprintf(w, "nothing was changed. To remove the %s copies run: maillens dedupe -apply   (back up the database first, see the README)\n", commas(r.Remove))
	}
	if r.Remove > 0 && !cfg.Sync.SkipDuplicates {
		fmt.Fprintln(w, "WARNING: sync.skip_duplicates is off: while Outlook still has these copies (in a data file that is open, or in the mailbox), the next sync indexes them again.")
	}
}
