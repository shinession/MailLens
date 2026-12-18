package main

import (
	"fmt"
	"io"
	"strings"
	"time"

	"maillens/internal/logx"
	"maillens/internal/model"
	"maillens/internal/store/pg"
)

func parseDate(s string, addDays int) (time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("%q is not a date, use YYYY-MM-DD", s)
	}
	return t.AddDate(0, 0, addDays), nil
}

// pageLine says where a page is among the results: "page 2 of 25, 1,234 found". A search by relevance ranks the newest
// matches only, so its number is what was ranked and has a plus sign.
func pageLine(total int64, truncated bool, size, page int) string {
	found := commas(total)
	if truncated {
		found += "+"
	}
	return fmt.Sprintf("page %d of %d, %s found", page, (total+int64(size)-1)/int64(size), found)
}

func cmdSearch(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("search", stderr)
	from := fs.String("from", "", "part of the sender name or address")
	since := fs.String("since", "", "received on or after this day (YYYY-MM-DD)")
	until := fs.String("until", "", "received on or before this day (YYYY-MM-DD)")
	folder := fs.String("folder", "", `folder path, for example "name@example.com\Inbox"; includes the folders below it`)
	attach := fs.Bool("attach", false, "only messages with attachments")
	sortBy := fs.String("sort", "relevance", "relevance or date")
	n := fs.Int("n", 20, "results per page")
	page := fs.Int("page", 1, "page number")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	size, pageNo := max(1, min(*n, 200)), max(1, *page)
	p := model.SearchParams{
		Query: strings.Join(fs.Args(), " "), From: *from, Folder: *folder, Attachments: *attach,
		Sort: *sortBy, Limit: size, Offset: (pageNo - 1) * size,
		// the command line runs on the computer of the mailbox owner, with the settings of the owner: all mail
		Scope: model.AllMail(),
	}
	if p.Sort != "date" {
		p.Sort = "relevance"
	}
	if p.Since, err = parseDate(*since, 0); err != nil {
		fmt.Fprintln(stderr, "maillens: -since:", err)
		return 2
	}
	if p.Until, err = parseDate(*until, 1); err != nil {
		fmt.Fprintln(stderr, "maillens: -until:", err)
		return 2
	}

	ctx, stop := interruptContext()
	defer stop()
	db, err := pg.Open(ctx, cfg.Postgres, cfg.Search.MaxCandidates, logx.Console("warn"))
	if err != nil {
		fmt.Fprintln(stderr, "maillens: PostgreSQL:", explainPG(err, cfg.Postgres))
		return 1
	}
	defer db.Close()
	res, err := db.Search(ctx, p)
	if err != nil {
		fmt.Fprintln(stderr, "maillens: search:", err)
		return 1
	}
	for i, h := range res.Hits {
		who := h.SenderName
		if who == "" {
			who = h.SenderEmail
		} else if h.SenderEmail != "" {
			who += " <" + h.SenderEmail + ">"
		}
		subject := h.Subject
		if subject == "" {
			subject = "(no subject)"
		}
		tags := "[" + h.FolderPath + "]"
		if h.HasAttachments {
			tags += " [attachment]"
		}
		fmt.Fprintf(stdout, "%3d. %s  %s\n     %s  %s\n", p.Offset+i+1, localTime(h.ReceivedAt), who, subject, tags)
		if snip := strings.Join(strings.Fields(h.Snippet), " "); snip != "" {
			snip = strings.NewReplacer(model.MarkStart, "*", model.MarkEnd, "*").Replace(snip)
			fmt.Fprintf(stdout, "     %s\n", snip)
		}
		fmt.Fprintln(stdout)
	}
	switch {
	case len(res.Hits) == 0:
		fmt.Fprintln(stdout, "no messages found (words such as \"the\" or \"after\" are ignored by the search)")
	default:
		fmt.Fprintf(stdout, "%d result(s) shown, %d ms", len(res.Hits), res.Took.Milliseconds())
		if res.Total > 0 {
			fmt.Fprint(stdout, "; ", pageLine(res.Total, res.Truncated, size, pageNo))
		}
		if res.HasMore {
			fmt.Fprintf(stdout, "; more on page %d (-page %d)", pageNo+1, pageNo+1)
		}
		if res.Truncated {
			fmt.Fprint(stdout, "; ranked among the newest matches only: narrow the query or use -sort date")
		}
		fmt.Fprintln(stdout)
	}
	return 0
}

func cmdStatus(args []string, stdout, stderr io.Writer) int {
	fs, cfgPath := newFlags("status", stderr)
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
	db, err := pg.Open(ctx, cfg.Postgres, cfg.Search.MaxCandidates, logx.Console("warn"))
	if err != nil {
		fmt.Fprintln(stderr, "maillens: PostgreSQL:", explainPG(err, cfg.Postgres))
		return 1
	}
	defer db.Close()
	v, err := db.SchemaVersion(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	if v == 0 {
		fmt.Fprintf(stdout, "schema %q does not exist yet: run 'maillens migrate' or 'maillens sync'\n", cfg.Postgres.Schema)
		return 0
	}
	st, err := db.Status(ctx, model.AllMail())
	if err != nil {
		fmt.Fprintln(stderr, "maillens:", err)
		return 1
	}
	fmt.Fprintf(stdout, "messages  : %s", commas(st.Messages))
	if st.Messages > 0 {
		fmt.Fprintf(stdout, " (received %s to %s)", localTime(st.Oldest)[:10], localTime(st.Newest)[:10])
	}
	fmt.Fprintf(stdout, "\ndatabase  : %s, PostgreSQL %s, schema %q\n", humanBytes(st.DBSizeBytes), st.ServerVersion, cfg.Postgres.Schema)
	if st.Mailbox != "" {
		fmt.Fprintf(stdout, "mailbox   : %s\n", st.Mailbox)
	}
	if boxes, err := db.RegisteredMailboxes(ctx); err == nil {
		for _, b := range boxes {
			if b.Schema == cfg.Postgres.Schema {
				fmt.Fprintf(stdout, "register  : number %d, %q, %s; %d mailbox(es) in the register of this database\n",
					b.Number, b.Name, b.Mode, len(boxes))
			}
		}
	}
	if st.Attachments > 0 || st.AttachmentsPending > 0 {
		fmt.Fprintf(stdout, "attachments: %s file(s), %s", commas(st.Attachments), humanBytes(st.AttachmentBytes))
		if st.AttachmentsPending > 0 {
			fmt.Fprintf(stdout, "; %s message(s) with attachments still to be saved", commas(st.AttachmentsPending))
		}
		fmt.Fprintln(stdout)
	}
	if st.RecipientsPending > 0 {
		fmt.Fprintf(stdout, "recipients: %s message(s) whose recipients are still to be read (until then people with a sign-in see less mail)\n", commas(st.RecipientsPending))
	}
	if r := st.LastRun; r != nil {
		fmt.Fprintf(stdout, "last sync : %s, took %s: added %d, updated %d, moved %d, deleted %d, unreadable %d\n",
			localTime(r.FinishedAt), r.FinishedAt.Sub(r.StartedAt).Round(time.Second), r.Added, r.Updated, r.Moved, r.Deleted, r.Failed)
		if r.Note != "" {
			fmt.Fprintf(stdout, "note      : %s\n", r.Note)
		}
	} else {
		fmt.Fprintln(stdout, "last sync : never")
	}
	return 0
}
