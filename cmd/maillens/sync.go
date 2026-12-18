package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maillens/internal/access"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"maillens/internal/attach"
	"maillens/internal/config"
	"maillens/internal/engine"
	"maillens/internal/hook"
	"maillens/internal/ingest"
	"maillens/internal/logx"
	"maillens/internal/mailer"
	"maillens/internal/model"
	"maillens/internal/selfupdate"
	"maillens/internal/source/outlook"
	"maillens/internal/store"
	"maillens/internal/store/pg"
	"maillens/internal/version"
	"maillens/internal/web"
)

func engineOptions(cfg *config.Config) engine.Options {
	return engine.Options{
		MirrorDeletions:   cfg.Sync.MirrorDeletions,
		MassDeletePercent: cfg.Sync.MassDeletePercent,
		MassDeleteMin:     cfg.Sync.MassDeleteMin,
		SkipDuplicates:    cfg.Sync.SkipDuplicates,
		Pause:             time.Duration(cfg.Sync.PauseMS) * time.Millisecond,
		BodyMaxChars:      cfg.Sync.BodyMaxChars,
		BatchSize:         cfg.Sync.BatchSize,
		Incremental:       cfg.Sync.Incremental,
		WatermarkOverlap:  time.Duration(cfg.Sync.WatermarkOverlapMinutes) * time.Minute,
		FullScanEvery:     time.Duration(cfg.Sync.FullScanHours) * time.Hour,
		CheckCounts:       cfg.Sync.CheckFolderCounts,
	}
}

// openAttachments returns what the engine needs to save attachments, or nil when attachments.dir is not set or cannot
// be used (the text of the mail is synchronised either way).
func openAttachments(cfg *config.Config, log *slog.Logger) *engine.Attachments {
	a := cfg.Attachments
	if a.Dir == "" {
		return nil
	}
	dir, err := attach.Open(a.Dir)
	if err != nil {
		log.Error("the attachment folder cannot be used: attachments are not saved in this run", "error", err)
		return nil
	}
	return &engine.Attachments{
		Files: dir, SkipTypes: a.SkipSet(), MaxBytes: int64(a.MaxSizeMB) << 20, MinFree: int64(a.MinFreeMB) << 20,
	}
}

// outlookHolder keeps the connection to an Outlook that this program started: it has no window, belongs to nobody else,
// and starting it takes much longer than a scan. An Outlook that a person started is only held while a run needs it.
type outlookHolder struct{ src *outlook.Source }

func (h *outlookHolder) close() {
	if h != nil && h.src != nil {
		_ = h.src.Close()
		h.src = nil
	}
}

// syncOnce runs one synchronisation: it takes the lock, connects to Outlook, and lets the engine do the work. hold may
// be nil; the background sync passes one.
func syncOnce(ctx context.Context, db *pg.DB, cfg *config.Config, log *slog.Logger, opt engine.Options, hold *outlookHolder) (res engine.Result, err error) {
	release, err := db.Lock(ctx)
	if err != nil {
		return engine.Result{}, err
	}
	defer release()

	src := (*outlook.Source)(nil)
	if hold != nil {
		src = hold.src
	}
	if src == nil {
		src, err = outlook.Open(outlook.Options{
			Stores: cfg.Outlook.Stores, ExcludeFolders: cfg.Outlook.ExcludeFolders, StartIfNeeded: cfg.Outlook.StartIfNeeded,
		}, log)
		if err != nil {
			return engine.Result{}, err
		}
		log.Info("connected to Outlook", "version", src.Version(), "without_window", src.StartedByUs())
		if hold != nil && src.StartedByUs() {
			hold.src = src
		}
	}
	held := hold != nil && hold.src == src
	defer func() {
		switch {
		case !held:
			_ = src.Close()
		case err != nil:
			hold.close() // a failed run: connect again next time
		}
	}()

	e := &engine.Engine{Src: src, DB: db, Log: log, Opt: opt, Attach: openAttachments(cfg, log)}
	return e.Run(ctx)
}

func printResult(w io.Writer, r engine.Result, dry bool) {
	prefix := "sync"
	if dry {
		prefix = "dry run (nothing was changed)"
	}
	fmt.Fprintf(w, "%s finished in %s: added %s, updated %s, moved %s, deleted %s, unchanged %s",
		prefix, r.Duration.Round(time.Second), commas(int64(r.Added)), commas(int64(r.Updated)), commas(int64(r.Moved)),
		commas(int64(r.Deleted)), commas(int64(r.Unchanged)))
	if r.Failed > 0 {
		fmt.Fprintf(w, ", unreadable %d", r.Failed)
	}
	if r.Skipped > 0 {
		fmt.Fprintf(w, ", vanished %d", r.Skipped)
	}
	if r.Duplicates > 0 {
		fmt.Fprintf(w, ", copies not indexed %s", commas(int64(r.Duplicates)))
	}
	if r.SendersFilled > 0 {
		fmt.Fprintf(w, ", sender addresses filled in %s", commas(int64(r.SendersFilled)))
	}
	fmt.Fprintln(w)
	if r.FullFolders+r.ChangeFolders > 0 {
		fmt.Fprintf(w, "folders: %d scanned completely, %d for changes only\n", r.FullFolders, r.ChangeFolders)
	}
	if c := r.Recipients; c.Messages+c.Failed+c.Gone+c.Abandoned > 0 {
		fmt.Fprintf(w, "recipients: %d message(s) read, %d failed, %d vanished", c.Messages, c.Failed, c.Gone)
		if c.Abandoned > 0 {
			fmt.Fprintf(w, "; stopped early with %d message(s) left: too many in a row could not be read (see the log)", c.Abandoned)
		}
		fmt.Fprintln(w)
	}
	if a := r.Attachments; a.Messages+a.Failed+a.Gone > 0 {
		fmt.Fprintf(w, "attachments: %d message(s), %s new file(s) (%s), %s already stored, %d skipped, %d failed\n",
			a.Messages, commas(int64(a.Saved)), humanBytes(a.Bytes), commas(int64(a.Known)), a.Skipped, a.Failed)
	}
	if c := r.Content; c.Messages+c.Failed+c.Gone+c.Abandoned+c.TooLarge > 0 {
		fmt.Fprintf(w, "layout and pictures: %d message(s), %s new picture(s) (%s), %s already stored, %d skipped, %d failed", c.Messages,
			commas(int64(c.Pictures)), humanBytes(c.Bytes), commas(int64(c.Known)), c.Skipped, c.Failed)
		if c.TooLarge > 0 {
			fmt.Fprintf(w, ", %d too large to keep (shown as text)", c.TooLarge)
		}
		if c.Abandoned > 0 {
			fmt.Fprintf(w, "; stopped early with %d message(s) left: too many in a row could not be read (see the log)", c.Abandoned)
		}
		fmt.Fprintln(w)
	}
	if r.ScanErrors > 0 {
		fmt.Fprintf(w, "WARNING: %d folder(s) could not be scanned; nothing was deleted from the affected store (see the log)\n", r.ScanErrors)
	}
	if r.DeletionsBlocked > 0 {
		fmt.Fprintf(w, "WARNING: %d message(s) that are gone from Outlook were not removed from the index (see the log)\n", r.DeletionsBlocked)
	}
}

// suggestSchema proposes the name of a schema for a mailbox: mb_ and the name of the mailbox as letters and digits.
func suggestSchema(mailboxKey string) string {
	name := strings.ToLower(strings.TrimPrefix(mailboxKey, "mailbox:"))
	var b strings.Builder
	b.WriteString("mb_")
	underscore := true // the prefix ends with one already
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			underscore = false
		} else if !underscore {
			b.WriteByte('_')
			underscore = true
		}
	}
	s := strings.TrimRight(b.String(), "_")
	if len(s) > 63 {
		s = s[:63]
	}
	return s
}

// explainMismatch says what to do when the schema belongs to another mailbox.
func explainMismatch(w io.Writer, err error) {
	var mm *store.MailboxMismatch
	if errors.As(err, &mm) {
		fmt.Fprintf(w, "Every mailbox needs its own schema, or the mail of two mailboxes would be mixed on the search page and each sync would delete the mail of the other.\n"+
			"Set postgres.schema in the config file to another name for this mailbox, for example %q.\n", suggestSchema(mm.Got))
	}
}

func cmdMigrate(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("migrate", stderr)
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	ctx, stop := interruptContext()
	defer stop()
	log := logx.Console(cfg.Log.Level)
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
	v, _ := db.SchemaVersion(ctx)
	fmt.Fprintf(stdout, "schema %q is at version %d\n", cfg.Postgres.Schema, v)
	return 0
}

func cmdSync(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("sync", stderr)
	storeFilter := fs.String("store", "", "only stores whose name or key contains this text")
	folderFilter := fs.String("folder", "", "only folders whose path contains this text")
	limit := fs.Int("limit", 0, "read at most this many messages, and save the attachments of as many, in this run (0 for all); for a first test try -limit 200")
	retry := fs.Bool("retry-failed", false, "read again the messages and attachments that could not be read last time")
	allowMass := fs.Bool("allow-mass-delete", false, "remove many messages from the index even though the safeguard refuses (a missing store looks like this)")
	dry := fs.Bool("dry-run", false, "scan and compare, change nothing")
	full := fs.Bool("full", false, "scan every folder completely instead of only for what changed since the last run")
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
	register(ctx, cfg, db, log) // the owner, the name and the folder of the mailbox stay current in the register

	opt := engineOptions(cfg)
	opt.StoreFilter, opt.FolderFilter, opt.Limit = *storeFilter, *folderFilter, *limit
	opt.RetryFailed, opt.AllowMassDelete, opt.DryRun, opt.Full = *retry, *allowMass, *dry, *full

	res, err := syncOnce(ctx, db, cfg, log, opt, nil)
	switch {
	case errors.Is(err, store.ErrLocked):
		fmt.Fprintln(stderr, "maillens:", err, "(another 'maillens sync' or 'maillens serve' is working on the same database)")
		return 1
	case errors.Is(err, store.ErrMailboxMismatch):
		fmt.Fprintln(stderr, "maillens:", err)
		explainMismatch(stderr, err)
		return 1
	case err != nil:
		printResult(stdout, res, *dry)
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	printResult(stdout, res, *dry)
	return 0
}

// cmdServe opens the search page and, unless told not to, keeps the index up to date from Outlook in a thread of its
// own. When Outlook is not running the page still works and the sync tries again a little later.
func cmdServe(args []string, stdout, stderr io.Writer) int {
	// The file of the program is taken before anything else: an update renames it, and Windows goes on reporting the path
	// the process was started from, which is where the new program is.
	exe, exeErr := os.Executable()
	fs, cfgPath := newFlags("serve", stderr)
	noSync := fs.Bool("no-sync", false, "only serve the page: do not keep the index up to date from Outlook (sync.background)")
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

	link := selfupdate.Attach()
	if cfg.Update.Enabled && link == nil {
		// A problem with the automatic update never keeps the page from running: it matters more than its updates.
		if err := canUpdate(exe, exeErr); err != nil {
			log.Error("automatic update is off", "error", err)
		} else {
			return launch(ctx, cfg, exe, append([]string{"serve"}, args...), log)
		}
	}
	if link != nil {
		go func() {
			select {
			case <-link.Gone():
				log.Info("the launcher of this service is stopping or gone, so this service stops")
				stop()
			case <-ctx.Done():
			}
		}()
	}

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
	// The mailbox goes into the register of the database, so that the pages with a sign-in on this database show it. With a
	// sign-in this page shows every mailbox of the register (docs/mailboxes.md); without one, only its own.
	box, registered := register(ctx, cfg, db, log)
	var multi *pg.Multi
	if cfg.Auth.Enabled && registered {
		multi = pg.NewMulti(db, box.Number)
	}

	// The port is opened before anything else, so that a port in use is reported at once; a service that takes the port
	// over from a running one gets it last, when it is ready to serve.
	takeOver := link != nil && link.TakeOver()
	var ln net.Listener
	if !takeOver {
		if ln, err = listen(ctx, cfg.Web.Listen, link); err != nil {
			fmt.Fprintln(stderr, "maillens: web server:", err)
			return 1
		}
	}
	closeEarly := func() {
		if ln != nil {
			_ = ln.Close()
		}
	}
	opt := web.Options{
		Reader: db, Log: log, PageSize: cfg.Web.PageSize, Version: version.Version, BasePath: cfg.Web.BasePath,
		AllowedHosts: cfg.Web.AllowedHosts, PhotoURLTemplate: cfg.Web.PhotoURLTemplate,
		OpenMessage: outlookOpener(cfg, log),
		Office: web.OfficeOptions{
			Enabled: cfg.Web.OfficeOpen.Enabled, Mode: cfg.Web.OfficeOpen.Mode,
			Excel: cfg.Web.OfficeOpen.Excel, Word: cfg.Web.OfficeOpen.Word, PowerPoint: cfg.Web.OfficeOpen.PowerPoint,
		},
	}
	if cfg.Auth.Enabled {
		var boxes access.Mailboxes // a nil *pg.Multi must not become an interface that is not nil
		if multi != nil {
			boxes = multi
		}
		stack, err := openAuth(ctx, cfg, log, boxes)
		if err != nil {
			closeEarly()
			fmt.Fprintln(stderr, "maillens: sign-in:", err)
			return 1
		}
		defer stack.Close()
		opt.Auth = stack.Service
		opt.People = stack.People
		opt.Accounts = stack.People // the people a mail can be shared with (a page of a register)
		// the clients of maillens sync their mailboxes through this page (docs/client.md)
		if cfg.Clients.Enabled {
			if multi == nil {
				log.Error("clients.enabled is on, but this page shows no register: the clients cannot sync through it (see the log above for why the mailbox was not registered)")
			} else {
				icfg := ingest.Config{
					BasePath: cfg.Web.BasePath, Home: db, Register: multi, Clients: cfg.Clients, Sync: cfg.Sync, Attach: cfg.Attachments,
					Resolve: stack.Resolver.Resolve, Session: stack.Service.Principal,
					Password: stack.Service.PasswordEnabled(), SSO: stack.Service.SSOEnabled(), Version: version.Version,
					Program: func() (string, error) { return exe, exeErr }, Log: log,
				}
				// the notices of unread mail of the clients that ask the page to send them, through the mail server of smtp
				if cfg.Clients.Notices {
					if err := cfg.SMTP.Check(); err != nil {
						log.Warn("clients.notices is on, but the smtp section is not complete: the clients can only send their notices themselves", "error", err)
					} else {
						icfg.Mail, icfg.MailFrom = mailer.New(smtpSettings(cfg)), cfg.SMTP.From
					}
				}
				ing := ingest.New(icfg)
				defer ing.Close()
				opt.Client = ing.Handler()
				log.Info("the clients of maillens may sync through this page", "allowed", len(cfg.Clients.Allowed), "attachments_dir", cfg.Clients.AttachmentsDir != "",
					"notices", icfg.Mail != nil)
			}
		}
	}
	var homeDir *attach.Dir
	if cfg.Attachments.Dir != "" {
		if dir, err := attach.Open(cfg.Attachments.Dir); err != nil {
			log.Warn("the attachment folder cannot be used: attachments cannot be downloaded", "error", err)
		} else {
			opt.Files, homeDir = dir, dir
		}
	}
	if multi != nil {
		opt.Reader, opt.Register = multi, multi
		files := &mailboxFiles{home: box.Number, homeDir: homeDir, boxes: multi, log: log, opened: map[string]*attach.Dir{}, at: map[string]time.Time{}}
		opt.FilesOf = files.of
		log.Info("the page shows the mailboxes of the register of the database", "home", box.Number, "mode", box.Mode)
	}
	var bg *background
	if cfg.Sync.Background && !*noSync {
		bg = newBackground(cfg, db, log)
		opt.Activity = bg.Activity
	} else {
		opt.Activity = func() model.SyncActivity { return model.SyncActivity{} }
	}
	// The notice of unread mail lives and dies with the sync: it needs the index to be kept up to date and the Outlook of this
	// computer, and a process that only searches (serve -no-sync, sync.background off) has neither.
	var notifier *hook.Notifier
	if noticeWanted(cfg, bg != nil) {
		notifier = newUnreadNotifier(cfg, db, log)
	}
	page, err := web.New(opt)
	if err != nil {
		closeEarly()
		fmt.Fprintln(stderr, "maillens: web server:", err)
		return 1
	}
	srv := web.NewHTTPServer(page.Handler())
	svc := &service{link: link, log: log}
	if link != nil {
		svc.drain = selfupdate.Follow(srv) // so that it can give the port up for a new program without dropping a request
		if cfg.Update.Enabled {
			svc.watcher = func() *selfupdate.Watcher { return newWatcher(cfg, exe, log) }
		}
	}
	svc.startWork = func(ctx context.Context) {
		if bg != nil {
			done := make(chan struct{})
			svc.workDone = append(svc.workDone, done)
			go func() { defer close(done); bg.loop(ctx) }()
		}
		if notifier != nil {
			fmt.Fprintf(stdout, "notice of unread mail: on (mail of the Inbox that is still unread %d minute(s) after it was received is listed in a mail to hooks.unread_notify.to)\n",
				cfg.Hooks.UnreadNotify.AfterMinutes)
			done := make(chan struct{})
			svc.workDone = append(svc.workDone, done)
			go func() { defer close(done); notifier.Run(ctx) }()
		}
	}
	if takeOver {
		if ln, err = listen(ctx, cfg.Web.Listen, link); err != nil {
			if ctx.Err() != nil {
				return 0 // stopped while it waited for the port
			}
			fmt.Fprintln(stderr, "maillens: web server:", err)
			return 1
		}
	}
	if link != nil {
		link.Listening(ln.Addr().String())
	}
	log.Info("the search page is open", "listen", ln.Addr().String(), "version", version.Version)
	where := "http://" + cfg.Web.Listen + cfg.Web.BasePath + "/"
	if cfg.Auth.Enabled {
		where += "   sign-in is on"
	} else {
		where += "   no sign-in: only this computer can open it"
	}
	if bg != nil {
		fmt.Fprintf(stdout, "search page: %s   syncing with Outlook every %d minute(s)   (Ctrl+C stops)\n", where, cfg.Sync.IntervalMinutes)
	} else {
		fmt.Fprintf(stdout, "search page: %s   not syncing: this process only searches   (Ctrl+C stops)\n", where)
	}
	if err := svc.run(ctx, srv, ln, exe); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, "maillens: web server:", err)
		return 1
	}
	return 0
}

// cmdRun is the old name of "serve", which now does what "run" did.
func cmdRun(args []string, stdout, stderr io.Writer) int { return cmdServe(args, stdout, stderr) }
