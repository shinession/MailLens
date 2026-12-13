package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"maillens/internal/config"
	"maillens/internal/hook"
	"maillens/internal/logx"
	"maillens/internal/mailer"
	"maillens/internal/source"
	"maillens/internal/source/outlook"
	"maillens/internal/store/pg"
	"maillens/internal/version"
)

// smtpSettings is the mail server of the configuration as the mailer wants it.
func smtpSettings(cfg *config.Config) mailer.Settings {
	s := cfg.SMTP
	return mailer.Settings{Host: s.Host, Port: s.Port, Security: s.Security, User: s.User, Password: s.Password, From: s.From}
}

// openWatcher connects to the running Outlook for one check of the notice of unread mail. Only the primary mailbox is opened
// (the data files are of no use to it and may be slow), and an Outlook that is not running is not started: the notice waits
// until a person has started it.
func openWatcher(cfg *config.Config, log *slog.Logger) (source.Watcher, error) {
	src, err := outlook.Open(outlook.Options{Stores: []string{"mailbox"}}, log)
	if err != nil {
		return nil, err
	}
	return src, nil
}

// noticeWanted says whether serve starts the notice of unread mail: it is switched on in the settings, and this process keeps the
// index up to date from the Outlook of this computer (syncing). A process that only searches has neither the index it needs to be
// fresh nor the Outlook, and a second process on the same database must not tell about the same mail.
func noticeWanted(cfg *config.Config, syncing bool) bool {
	return syncing && cfg.Hooks.UnreadNotify.Enabled
}

// newUnreadNotifier makes the notice of unread mail from the configuration. The mail of the addresses that it sends to and from,
// and of the owner of the mailbox, is never told about. The login of the mail server (smtp.user) is not among them (0.2.4): it
// is often a service account whose mail the owner wants to hear about, and what a notice that comes back says it is from is
// smtp.from.
func newUnreadNotifier(cfg *config.Config, db *pg.DB, log *slog.Logger) *hook.Notifier {
	n := cfg.Hooks.UnreadNotify
	var never []string
	for _, a := range []string{n.To, cfg.SMTP.From, cfg.Auth.OwnerEmail} {
		if a = strings.ToLower(strings.TrimSpace(a)); strings.Contains(a, "@") {
			never = append(never, a)
		}
	}
	return &hook.Notifier{
		Set: hook.Settings{
			To: n.To, After: time.Duration(n.AfterMinutes) * time.Minute, MaxAge: time.Duration(n.MaxAgeMinutes) * time.Minute,
			ExcerptChars: n.BodyChars, Never: never,
		},
		Store: db, Log: log,
		Open: func(ctx context.Context) (source.Watcher, error) { return openWatcher(cfg, log) },
		Mail: mailer.New(smtpSettings(cfg)),
	}
}

// refusingMail is the mail server of a dry run: there is none. A dry run looks and counts and sends nothing, so it is not
// given a way to send; a send that is asked for anyway is an error and never a mail.
type refusingMail struct{}

func (refusingMail) Send(context.Context, string, string, string) error {
	return errors.New("a dry run sends nothing")
}

// newDryRunNotifier makes the notifier of "maillens hook -dry-run": the settings of the notice itself, the real index and the
// real Outlook (read only), no mail server, and a check that records nothing.
func newDryRunNotifier(cfg *config.Config, db *pg.DB, log *slog.Logger) *hook.Notifier {
	n := newUnreadNotifier(cfg, db, log)
	n.DryRun = true
	n.Mail = refusingMail{}
	return n
}

// cmdHook tries the notice of unread mail: -test sends one test mail through the mail server of the configuration, -dry-run
// does one check of the unread mail and says what the notice would do. The notice itself runs inside "serve".
func cmdHook(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("hook", stderr)
	test := fs.Bool("test", false, "send a test mail to hooks.unread_notify.to through the mail server of smtp.*; nothing of the index is read")
	dry := fs.Bool("dry-run", false, "check the unread mail once, the way the notice does, and say how many mails it would tell about; nothing is sent or recorded")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if *test == *dry {
		fmt.Fprintln(stderr, "maillens: hook needs -test or -dry-run (the notice itself runs inside serve when hooks.unread_notify.enabled is true)")
		return 2
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	// the notice need not be switched on to try it: the settings are checked the way they are when it is
	if err := cfg.CheckUnreadNotify(); err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	ctx, stop := interruptContext()
	defer stop()

	if *test {
		subject, body := hook.SampleNotice(version.Version)
		if err := mailer.New(smtpSettings(cfg)).Send(ctx, cfg.Hooks.UnreadNotify.To, subject, body); err != nil {
			fmt.Fprintln(stderr, "maillens: the test mail was not sent:", err)
			return 1
		}
		fmt.Fprintln(stdout, "test mail sent: the mail server accepted it for hooks.unread_notify.to (look in that mailbox, and in its spam folder)")
		return 0
	}

	log, closer, err := logx.New(cfg.Log.Dir, cfg.Log.Level)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: log folder:", err)
		return 1
	}
	defer closer.Close()
	warnUnknown(log, cfg)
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
	n := newDryRunNotifier(cfg, db, log)
	res, err := n.Tick(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	printDryRun(stdout, cfg.Hooks.UnreadNotify, res)
	return 0
}

// printDryRun says what a check of the notice found, with counts only.
func printDryRun(w io.Writer, n config.UnreadNotify, r hook.Result) {
	fmt.Fprintln(w, "dry run (nothing was sent, nothing was recorded)")
	switch {
	case r.Braked:
		fmt.Fprintf(w, "no notice would go out now: %d notices were sent in the last hour, the limit\n", hook.MaxNoticesPerHour)
		return
	case r.Waiting:
		fmt.Fprintln(w, "Outlook cannot be reached (or cannot say where the Inbox is): it must be running, at the same privilege level as this program. The notice waits until it is.")
		return
	}
	fmt.Fprintf(w, "unread in the index, in the Inbox, received %d to %d minutes ago, not decided about yet: %d\n", n.AfterMinutes, n.MaxAgeMinutes, r.Due)
	fmt.Fprintf(w, "  Outlook says they are still unread, so a notice would list them: %d\n", r.Would)
	fmt.Fprintf(w, "  Outlook says they are read already: %d\n", r.Read)
	fmt.Fprintf(w, "  moved or deleted in Outlook meanwhile: %d\n", r.Gone)
	fmt.Fprintf(w, "  mail from an address that is never told about (the notice's own, the account's own): %d\n", r.Skipped)
	if r.Retry > 0 {
		fmt.Fprintf(w, "  Outlook could not say for %d; the next check asks again\n", r.Retry)
	}
}
