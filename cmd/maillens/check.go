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
	"maillens/internal/mailhtml"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/source/outlook"
	"maillens/internal/store"
	"maillens/internal/store/pg"
	"maillens/internal/version"
)

// withTimeout runs fn and gives up waiting after d. A COM call that hangs cannot be interrupted, so the goroutine is
// left behind; "check" ends the process soon after anyway.
func withTimeout[T any](d time.Duration, what string, fn func() (T, error)) (T, error) {
	type result struct {
		v   T
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := fn()
		ch <- result{v, err}
	}()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-time.After(d):
		var zero T
		return zero, fmt.Errorf("%s did not finish within %s", what, d)
	}
}

func cmdCheck(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("check", stderr)
	verbose := fs.Bool("v", false, "list the stores and folders that would be indexed")
	forUpdate := fs.Bool("update", false, "the check of a new program before it takes over (automatic update): everything but Outlook")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	fmt.Fprintf(stdout, "maillens %s\n", version.Version)
	row := func(label, status, detail string) {
		fmt.Fprintf(stdout, "%-13s: %-6s %s\n", label, status, detail)
	}

	cfg, ok := checkConfig(*cfgPath, row)
	if !ok {
		return 1
	}

	ctx, stop := interruptContext()
	defer stop()
	failed := false

	if !checkPostgres(ctx, cfg, row) {
		failed = true
	}
	if !checkAuth(ctx, cfg, row) {
		failed = true
	}
	checkAttachments(cfg, row)
	if *forUpdate {
		// Outlook is left out: the running service is connected to it, and the new program connects once it serves.
		if failed {
			return 1
		}
		fmt.Fprintln(stdout, "everything a new program needs before it takes over is in place (Outlook is not checked)")
		return 0
	}
	if !checkOutlook(ctx, cfg, *verbose, stdout, row) {
		failed = true
	}
	if failed {
		return 1
	}
	fmt.Fprintln(stdout, "everything needed for 'maillens serve' and 'maillens sync' is in place")
	return 0
}

func checkPostgres(ctx context.Context, cfg *config.Config, row func(label, status, detail string)) bool {
	p := cfg.Postgres
	db, err := pg.Open(ctx, p, cfg.Search.MaxCandidates, logx.Console("warn"))
	if err != nil {
		row("PostgreSQL", "FAILED", explainPG(err, p))
		return false
	}
	defer db.Close()
	server, _ := db.ServerVersion(ctx)
	where := fmt.Sprintf("%s:%d database %s, server %s", p.Host, p.Port, p.Database, server)
	v, err := db.SchemaVersion(ctx)
	switch {
	case err != nil:
		row("PostgreSQL", "FAILED", where+": "+err.Error())
		return false
	case v == 0:
		row("PostgreSQL", "ok", where+fmt.Sprintf("; schema %q is not created yet, 'maillens migrate' (or the first sync) creates it", p.Schema))
	case v < pg.LatestSchemaVersion():
		row("PostgreSQL", "ok", where+fmt.Sprintf("; schema %q is at version %d, 'maillens migrate' brings it to %d", p.Schema, v, pg.LatestSchemaVersion()))
	default:
		st, err := db.Status(ctx, model.AllMail())
		if err != nil {
			row("PostgreSQL", "FAILED", where+": "+err.Error())
			return false
		}
		row("PostgreSQL", "ok", where+fmt.Sprintf("; schema %q, %s messages indexed", p.Schema, commas(st.Messages)))
	}
	return true
}

// checkOutlook connects to Outlook and reads a little: it prints counts and timings, never mail content.
func checkOutlook(ctx context.Context, cfg *config.Config, verbose bool, out io.Writer, row func(label, status, detail string)) bool {
	log := logx.Console("warn")
	opt := outlook.Options{Stores: cfg.Outlook.Stores, ExcludeFolders: cfg.Outlook.ExcludeFolders, StartIfNeeded: cfg.Outlook.StartIfNeeded}
	src, err := withTimeout(30*time.Second, "connecting to Outlook", func() (*outlook.Source, error) { return outlook.Open(opt, log) })
	if err != nil {
		row("Outlook", "FAILED", err.Error())
		return false
	}
	defer src.Close()
	row("Outlook", "ok", "version "+src.Version())

	// Outlook records no sender address on most of the mail that the account sent itself; the scan fills it in from here.
	if id, err := withTimeout(30*time.Second, "reading the account of Outlook", func() (outlook.Identity, error) { return src.Identity(ctx), nil }); err == nil && id.Known() {
		row("own address", "ok", "known: the mail that you sent yourself shows it as the sender")
	} else {
		row("own address", "warn", "Outlook does not say which address this account has (is it an account that is not an Exchange account?): the mail that you sent yourself may show no sender address")
	}

	stores, err := withTimeout(60*time.Second, "listing the stores", func() ([]source.Store, error) { return src.Stores(ctx) })
	if err != nil {
		row("stores", "FAILED", err.Error())
		return false
	}
	if len(stores) == 0 {
		row("stores", "FAILED", "no primary mailbox or attached .pst file matches outlook.stores in the config")
		return false
	}
	if !checkMailbox(ctx, cfg, stores, row) {
		return false
	}

	var firstFolders []source.Folder
	for _, st := range stores {
		folders, err := withTimeout(5*time.Minute, "listing the folders", func() ([]source.Folder, error) { return src.Folders(ctx, st) })
		switch {
		case err != nil && !errors.Is(err, source.ErrPartial):
			row("store "+st.Kind, "FAILED", err.Error())
			return false
		case err != nil:
			row("store "+st.Kind, "warn", fmt.Sprintf("%d mail folders, but not all could be listed: %v", len(folders), err))
		default:
			row("store "+st.Kind, "ok", fmt.Sprintf("%d mail folders", len(folders)))
		}
		if verbose {
			fmt.Fprintf(out, "    %s\n", st.DisplayName)
			for _, f := range folders {
				fmt.Fprintf(out, "      %s\n", f.Path)
			}
		}
		firstFolders = append(firstFolders, folders...)
	}

	return readTest(ctx, src, firstFolders, row)
}

// readTest scans the first folder that has mail and reads one body, to find out how fast Outlook answers and whether
// its security prompt gets in the way. It prints numbers only.
func readTest(ctx context.Context, src *outlook.Source, folders []source.Folder, row func(label, status, detail string)) bool {
	for i, f := range folders {
		if i >= 8 {
			break
		}
		var metas []model.Meta
		start := time.Now()
		_, err := withTimeout(2*time.Minute, "scanning a folder", func() (struct{}, error) {
			return struct{}{}, src.ListMeta(ctx, f, source.ListOptions{}, func(m model.Meta) error {
				metas = append(metas, m)
				if len(metas) >= 50 {
					return source.ErrStop
				}
				return nil
			})
		})
		if err != nil {
			row("read test", "FAILED", "scanning a folder: "+err.Error())
			return false
		}
		if len(metas) == 0 {
			continue
		}
		scan := time.Since(start)

		start = time.Now()
		c, err := withTimeout(20*time.Second, "reading a message", func() (model.Content, error) {
			return src.Fetch(ctx, f.StoreKey, metas[0].EntryID, metas[0].HasAttachments)
		})
		if err != nil {
			hint := ""
			if errors.Is(err, context.DeadlineExceeded) || err.Error() == "reading a message did not finish within 20s" {
				hint = ". Outlook may be showing a security prompt (programmatic access): answer it, or check File > Options > Trust Center > Trust Center Settings > Programmatic Access"
			}
			row("read test", "FAILED", "reading a message: "+err.Error()+hint)
			return false
		}
		row("read test", "ok", fmt.Sprintf("%d rows scanned in %d ms; one message read in %d ms (%s characters)",
			len(metas), scan.Milliseconds(), time.Since(start).Milliseconds(), commas(int64(len([]rune(c.Body))))))
		return checkRecipients(ctx, src, f.StoreKey, metas, row) && checkLayout(ctx, src, f.StoreKey, metas, row)
	}
	row("read test", "warn", "the first folders are empty, nothing was read")
	return true
}

// checkRecipients reads the recipients of some of the scanned messages and says how many of them came with an SMTP
// address. Who may see a message depends on those addresses: a recipient without one cannot be matched to a person. It
// prints numbers only, never a name or an address.
func checkRecipients(ctx context.Context, src *outlook.Source, storeKey string, metas []model.Meta, row func(label, status, detail string)) bool {
	var messages, recipients, withAddress, bcc int
	start := time.Now()
	for _, m := range metas[:min(len(metas), 20)] {
		rs, err := withTimeout(20*time.Second, "reading the recipients of a message", func() (model.Recipients, error) {
			return src.Recipients(ctx, storeKey, m.EntryID)
		})
		if errors.Is(err, source.ErrGone) {
			continue
		}
		if err != nil {
			row("recipients", "FAILED", err.Error())
			return false
		}
		messages++
		for _, r := range rs.List {
			recipients++
			if r.Address != "" {
				withAddress++
			}
			if r.Kind == model.RcptBcc {
				bcc++
			}
		}
	}
	took := time.Since(start).Milliseconds()
	switch {
	case messages == 0:
		row("recipients", "warn", "none of the first messages could be read again")
	case recipients == 0:
		row("recipients", "ok", fmt.Sprintf("%d messages read in %d ms, none has a recipient (drafts or notes)", messages, took))
	case withAddress == 0:
		row("recipients", "FAILED", fmt.Sprintf("none of %d recipients of %d messages has an SMTP address: the web page could not tell who a message is about", recipients, messages))
		return false
	case withAddress < recipients:
		row("recipients", "warn", fmt.Sprintf("%d of %d recipients of %d messages have an SMTP address; the others (names that never resolved, ...) cannot be matched to a person (%d ms)",
			withAddress, recipients, messages, took))
	default:
		row("recipients", "ok", fmt.Sprintf("all %d recipients of %d messages have an SMTP address (%d in Bcc lists), read in %d ms", recipients, messages, bcc, took))
	}
	return true
}

// checkLayout reads the layout of some of the scanned messages the way the content pass does (without saving any picture)
// and says how many of the pictures that their HTML refers to were found among their attachments. A picture that is not
// found is not shown in the web page. It prints numbers only.
func checkLayout(ctx context.Context, src *outlook.Source, storeKey string, metas []model.Meta, row func(label, status, detail string)) bool {
	var messages, html, refs, found, unread int
	start := time.Now()
	for _, m := range metas[:min(len(metas), 20)] {
		d, err := withTimeout(30*time.Second, "reading the layout of a message", func() (source.Display, error) {
			return src.Display(ctx, storeKey, m.EntryID, func(source.InlineImage) (string, bool) { return "", false })
		})
		if errors.Is(err, source.ErrGone) {
			continue
		}
		if err != nil {
			row("layout", "FAILED", err.Error())
			return false
		}
		messages++
		if m.Unread {
			unread++
		}
		if d.HTML == "" {
			continue
		}
		html++
		refs += len(mailhtml.CIDRefs(d.HTML))
		for _, o := range d.Inline {
			found += len(o.Refs)
		}
	}
	took := time.Since(start).Milliseconds()
	switch {
	case messages == 0:
		row("layout", "warn", "none of the first messages could be read again")
	case refs > found:
		row("layout", "warn", fmt.Sprintf("%d messages read in %d ms, %d with HTML; %d of the %d pictures that the HTML refers to were found among the attachments, the others are not shown by the page (%d unread)",
			messages, took, html, found, refs, unread))
	default:
		row("layout", "ok", fmt.Sprintf("%d messages read in %d ms, %d with HTML, %d pictures referred to and found (%d of the messages are unread)", messages, took, html, refs, unread))
	}
	return true
}

// checkAttachments looks at the attachment folder: whether it can be used, and how much room it has.
func checkAttachments(cfg *config.Config, row func(label, status, detail string)) {
	a := cfg.Attachments
	if a.Dir == "" {
		row("attachments", "ok", "not saved: attachments.dir is not set, only the names of the attachments are indexed")
		return
	}
	dir, err := attach.Open(a.Dir)
	if err != nil {
		row("attachments", "FAILED", err.Error())
		return
	}
	free, err := dir.FreeBytes()
	switch {
	case err != nil:
		row("attachments", "ok", a.Dir+" (free space unknown: "+err.Error()+")")
	case free < int64(a.MinFreeMB)<<20:
		row("attachments", "warn", fmt.Sprintf("%s has %s free, less than attachments.min_free_mb: saving would stop at once", a.Dir, humanBytes(free)))
	default:
		row("attachments", "ok", fmt.Sprintf("%s, %s free; %d file type(s) are skipped", a.Dir, humanBytes(free), len(a.SkipTypes)))
	}
}

// checkMailbox tells whether the schema may be written by the mailbox that Outlook has: a schema belongs to one mailbox.
func checkMailbox(ctx context.Context, cfg *config.Config, stores []source.Store, row func(label, status, detail string)) bool {
	key := ""
	for _, st := range stores {
		if st.Kind == "mailbox" {
			key = st.Key
			break
		}
	}
	if key == "" {
		row("mailbox", "warn", "outlook.stores has no primary mailbox: the schema is not tied to a mailbox, so nothing stops another mailbox from using it")
		return true
	}
	db, err := pg.Open(ctx, cfg.Postgres, cfg.Search.MaxCandidates, logx.Console("warn"))
	if err != nil {
		row("mailbox", "FAILED", explainPG(err, cfg.Postgres))
		return false
	}
	defer db.Close()
	if v, _ := db.SchemaVersion(ctx); v < 2 {
		row("mailbox", "ok", key+" (the schema is not migrated yet: the first sync ties it to this mailbox)")
		return true
	}
	err = db.BindMailbox(ctx, key, false)
	var mm *store.MailboxMismatch
	switch {
	case err == nil:
		row("mailbox", "ok", fmt.Sprintf("%s, schema %q", key, cfg.Postgres.Schema))
		return true
	case errors.As(err, &mm):
		row("mailbox", "FAILED", fmt.Sprintf("schema %q belongs to %s, but this Outlook's mailbox is %s. Set postgres.schema to another name, for example %q",
			cfg.Postgres.Schema, mm.Bound, mm.Got, suggestSchema(mm.Got)))
		return false
	}
	row("mailbox", "FAILED", err.Error())
	return false
}
