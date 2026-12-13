package main

import (
	"errors"
	"fmt"
	"io"
	"sort"

	"maillens/internal/config"
	"maillens/internal/logx"
	"maillens/internal/model"
	"maillens/internal/store"
	"maillens/internal/store/pg"
)

// cmdFixSenders gives the messages whose sender has no address the address of the owner of the mailbox. Outlook records no
// sender address on most of the mail that the account sent itself, so the index has the name of the sender and nothing
// else for it: no picture on the page, and the mail cannot be told from mail of other people. The sync fills the address in
// for the mail that Outlook still has (see "sync"); this command is for what is stored already, in a data file that Outlook
// has no longer open too. Without -apply nothing is changed: it only says what it would do.
func cmdFixSenders(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("fixsenders", stderr)
	apply := fs.Bool("apply", false, "give the address to the messages (without it nothing is changed and only the numbers are shown)")
	all := fs.Bool("all", false, "give it to every message without a sender address, not only to the ones that have the name of the owner")
	as := fs.String("as", "", "the e-mail address of the owner of the mailbox (default: auth.owner_email of the config)")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	owner, err := ownerAddress(cfg, *as)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 2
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
		// A sync that reads mail meanwhile would make the numbers stale.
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

	rep, err := db.FixSenders(ctx, owner, *apply, *all)
	if err == nil {
		printSenders(stdout, rep, owner, *apply, *all)
	}
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	if rep.Fixed > 0 {
		log.Info("the owner's address was given to messages without a sender address", "changed", rep.Fixed, "without_address", rep.NoAddress, "all", *all)
	}
	return 0
}

// ownerAddress is the address that the messages are given: the one that was asked for, else auth.owner_email.
func ownerAddress(cfg *config.Config, asked string) (string, error) {
	owner := model.NormalizeAddress(asked)
	if owner == "" {
		owner = model.NormalizeAddress(cfg.Auth.OwnerEmail)
	}
	if owner == "" {
		return "", errors.New("the e-mail address of the owner of the mailbox is needed: set auth.owner_email in the config file, or run maillens fixsenders -as <address>")
	}
	if !model.ValidAddress(owner) {
		return "", fmt.Errorf("%q is not an e-mail address: give the address of the owner of the mailbox with -as <address>, or set auth.owner_email", owner)
	}
	return owner, nil
}

func printSenders(w io.Writer, r model.SenderReport, owner string, applied, all bool) {
	row := func(n int64, what string) { fmt.Fprintf(w, "%14s  %s\n", commas(n), what) }
	row(r.Messages, "messages in the index")
	row(r.NoAddress, "have a sender without an address")
	stores := make([]string, 0, len(r.ByStore))
	for k := range r.ByStore {
		stores = append(stores, k)
	}
	sort.Strings(stores)
	for _, k := range stores {
		fmt.Fprintf(w, "%14s    in %s\n", commas(r.ByStore[k]), k)
	}
	row(r.OwnName, "of them: the sender's name is one that "+owner+" has in the index")
	row(r.OtherName, "of them: another name, or none")
	listed := int64(0)
	for _, c := range r.OtherNames {
		name := c.Name
		if name == "" {
			name = "(no name)"
		}
		fmt.Fprintf(w, "%14s    %s\n", commas(c.N), name)
		listed += c.N
	}
	if rest := r.OtherName - listed; rest > 0 && listed > 0 {
		fmt.Fprintf(w, "%14s    with other names\n", commas(rest))
	}

	// A run that failed (a count that differs, the lock) is an error that the caller prints instead of this report, so an
	// apply that changed nothing had nothing to change.
	switch {
	case applied && r.Fixed > 0:
		fmt.Fprintf(w, "changed %s messages: they show %s as the sender now.\n", commas(r.Fixed), owner)
	case r.NoAddress == 0:
		fmt.Fprintln(w, "nothing to change: every sender has an address")
	case r.Fix == 0:
		fmt.Fprintf(w, "nothing was changed: no message has the name of the owner. To give %s to all %s messages without an address run: maillens fixsenders -apply -all\n", owner, commas(r.NoAddress))
	default:
		fmt.Fprintf(w, "nothing was changed. To give %s to the %s messages that have the name of the owner run: maillens fixsenders -apply   (back up the database first, see the README)\n", owner, commas(r.Fix))
	}
	if r.OtherName > 0 && !all {
		fmt.Fprintf(w, "The %s messages with another name stay as they are: a message without a sender address is not always one of the owner's. If they all are, run: maillens fixsenders -apply -all\n", commas(r.OtherName))
	}
}
