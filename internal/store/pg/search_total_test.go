package pg

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"maillens/internal/model"
)

// ---- the statement that counts (no database) -------------------------------------------------------------------------

// whereOfStatement is the part of a statement between the table and the end of its conditions (the marker that ends them,
// or the end of the statement when there is none): what says which messages it is about.
func whereOfStatement(t *testing.T, sql, end string) string {
	t.Helper()
	i := strings.Index(sql, `.message m`)
	if i < 0 {
		t.Fatalf("no table in: %s", sql)
	}
	rest := sql[i+len(`.message m`):]
	if j := strings.Index(rest, end); end != "" && j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// The pages are counted from the number of messages that the search matches, and that number is the one of the search: a
// condition that the count lacks lets it count mail that the results never show, and one that only the count has makes the
// last pages empty.
func TestTheCountHasTheConditionsOfTheSearch(t *testing.T) {
	since, until := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	filters := map[string]model.SearchParams{
		"none":        {},
		"from":        {From: "jane"},
		"since":       {Since: since},
		"until":       {Until: until},
		"folder":      {Folder: `box\Inbox`},
		"attachments": {Attachments: true},
		"unread":      {Unread: true},
		"all":         {From: "jane", Since: since, Until: until, Folder: `box\Inbox`, Attachments: true, Unread: true},
	}
	scopes := map[string]model.Scope{"all": model.AllMail(), "person": model.MailOf("una@example.com"), "nobody": {}}
	for scopeName, scope := range scopes {
		for _, query := range []string{"", "invoice"} {
			for name, f := range filters {
				p := f
				p.Query, p.Sort, p.Limit, p.Offset, p.Scope = query, "date", 50, 100, scope
				what := "scope=" + scopeName + " query=" + query + " filter=" + name

				// the search of the newest first is the plain one: its conditions are between the table and ORDER BY
				search, _ := buildSearchSQL("maillens", p, 5000)
				count, args := buildCountSQL("maillens", p, 0)
				checkPlaceholders(t, what, count, args)
				if got, want := whereOfStatement(t, count, ""), whereOfStatement(t, search, " ORDER BY"); got != want {
					t.Errorf("%s: the count does not match the messages that the search shows:\n count  %s\n search %s", what, got, want)
				}
				if strings.Contains(count, "LIMIT") || strings.Contains(count, "OFFSET") || strings.Contains(count, "ORDER BY") {
					t.Errorf("%s: a count has no page and no order: %s", what, count)
				}

				// with a limit it counts that many at most
				limited, largs := buildCountSQL("maillens", p, 5000)
				checkPlaceholders(t, what+" (limited)", limited, largs)
				if len(largs) == 0 || largs[len(largs)-1] != 5000 || !strings.Contains(limited, "LIMIT $"+fmt.Sprint(len(largs))) {
					t.Errorf("%s: the limit travels as the last argument: %v in %s", what, largs, limited)
				}
			}
		}
	}
}

// Who may see the mail is part of the count, as it is of everything that reads: how many messages a search found must not
// tell a person how much mail there is that is not theirs.
func TestTheCountIsLimitedToTheScope(t *testing.T) {
	for _, limit := range []int{0, 5000} {
		for _, query := range []string{"", "invoice"} {
			p := model.SearchParams{Query: query, Scope: model.MailOf("Una@Example.com")}
			sql, args := buildCountSQL("maillens", p, limit)
			if !strings.Contains(sql, "m.people && $1::text[]") {
				t.Errorf("limit=%d query=%q: the scope is the first condition of the count: %s", limit, query, sql)
			}
			if got, ok := args[0].([]string); !ok || len(got) != 1 || got[0] != "una@example.com" {
				t.Errorf("limit=%d query=%q: the addresses travel as one lower case argument, got %#v", limit, query, args[0])
			}
			all, _ := buildCountSQL("maillens", model.SearchParams{Query: query, Scope: model.AllMail()}, limit)
			if strings.Contains(all, "people") {
				t.Errorf("the owner of the mailbox is not limited: %s", all)
			}
			none, _ := buildCountSQL("maillens", model.SearchParams{Query: query}, limit)
			if !strings.Contains(none, "FALSE") {
				t.Errorf("a count that does not say who asks counts nothing: %s", none)
			}
		}
	}
}

// ---- when the page says the total, and when something has to count --------------------------------------------------

// countsAnything runs totalOf on a database that has no connection: a call that needs a statement fails on it.
func countsAnything(d *DB, p model.SearchParams, hits int, more bool, candidates int64) (total int64, counted bool) {
	defer func() {
		if recover() != nil {
			counted = true
		}
	}()
	total, _ = d.totalOf(context.Background(), p, hits, more, candidates)
	return total, false
}

func TestThePageSaysHowManyMessagesThereAreWhenItCan(t *testing.T) {
	d := &DB{schema: "maillens", maxCandidates: 5000}
	browse := model.SearchParams{Limit: 3}
	by := func(sort string, offset int) model.SearchParams {
		return model.SearchParams{Query: "invoice", Sort: sort, Limit: 3, Offset: offset}
	}
	at := func(p model.SearchParams, offset int) model.SearchParams { p.Offset = offset; return p }
	cases := []struct {
		name       string
		p          model.SearchParams
		hits       int
		more       bool
		candidates int64
		total      int64 // when the page says it
		counts     bool  // when a statement has to
	}{
		{"nothing found", browse, 0, false, 0, 0, false},
		{"nothing found by relevance", by("relevance", 0), 0, false, 0, 0, false},
		{"all of it fits on the first page", browse, 2, false, 0, 2, false},
		{"the last page", at(browse, 6), 1, false, 0, 7, false},
		{"a full last page", at(browse, 6), 3, false, 0, 9, false},
		{"by date, the last page", by("date", 6), 1, false, 0, 7, false},
		{"by relevance every row says how many were ranked", by("relevance", 0), 3, true, 7, 7, false},
		{"by relevance, on a later page", by("relevance", 3), 3, true, 7, 7, false},
		{"by relevance, the last page", by("relevance", 6), 1, false, 7, 7, false},

		{"more pages follow", browse, 3, true, 0, 0, true},
		{"by date, more pages follow", by("date", 0), 3, true, 0, 0, true},
		{"the page is beyond the end", at(browse, 30), 0, false, 0, 0, true},
		{"by relevance the page is beyond the end", by("relevance", 30), 0, false, 0, 0, true},
		{"by date the page is beyond the end", by("date", 30), 0, false, 0, 0, true},
	}
	for _, c := range cases {
		total, counted := countsAnything(d, c.p, c.hits, c.more, c.candidates)
		if counted != c.counts {
			t.Errorf("%s: counted=%v, want %v (a statement is for the pages that cannot say it, and only for those)", c.name, counted, c.counts)
		}
		if !c.counts && total != c.total {
			t.Errorf("%s: total %d, want %d", c.name, total, c.total)
		}
	}
}

// ---- against a database ----------------------------------------------------------------------------------------------

// seedInvoices stores n invented messages that all hold the word "invoice", the newest one first by number (number 1 is
// the newest), all about una@example.com.
func seedInvoices(t *testing.T, d *DB, n int) {
	t.Helper()
	var ms []model.Message
	for i := 1; i <= n; i++ {
		m := withPeople(fmt.Sprintf("N%02d", i), `box\Inbox`, fmt.Sprintf("Invoice %02d", i), "The invoice number is "+fmt.Sprint(i)+".",
			"jane@example.com", rcpt(model.RcptTo, "Una", "una@example.com"))
		m.ReceivedAt = day(11, 28).Add(-time.Duration(i) * time.Hour)
		ms = append(ms, m)
	}
	if err := d.Upsert(context.Background(), ms); err != nil {
		t.Fatal(err)
	}
}

// shapes are the three statements of a search: ranked, by date, and without words (the newest first).
var shapes = []struct{ name, query, sort string }{
	{"relevance", "invoice", "relevance"},
	{"date", "invoice", "date"},
	{"newest", "", ""},
}

func TestSearchSaysHowManyMessagesItHasInAll(t *testing.T) {
	d := openIT(t)
	seedInvoices(t, d, 7)
	ctx := context.Background()
	for _, shape := range shapes {
		for _, c := range []struct {
			offset, limit, hits int
			more                bool
		}{
			{0, 3, 3, true}, {3, 3, 3, true}, {6, 3, 1, false}, // pages of three
			{9, 3, 0, false}, {30, 3, 0, false}, // pages beyond the end still say how many there are
			{0, 50, 7, false}, {0, 7, 7, false}, {0, 6, 6, true}, // a page that holds the end, exactly, and one less
		} {
			r, err := d.Search(ctx, model.SearchParams{Query: shape.query, Sort: shape.sort, Limit: c.limit, Offset: c.offset, Scope: model.AllMail()})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Hits) != c.hits || r.HasMore != c.more || r.Total != 7 || r.Truncated {
				t.Errorf("%s offset %d limit %d: %d hits, more=%v, total %d, truncated=%v; want %d hits, more=%v, total 7",
					shape.name, c.offset, c.limit, len(r.Hits), r.HasMore, r.Total, r.Truncated, c.hits, c.more)
			}
		}
	}

	// nothing found: nothing in all, on the first page and beyond it
	for _, sortBy := range []string{"relevance", "date"} {
		for _, offset := range []int{0, 3} {
			r, err := d.Search(ctx, model.SearchParams{Query: "nonexistentword", Sort: sortBy, Limit: 3, Offset: offset, Scope: model.AllMail()})
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Hits) != 0 || r.Total != 0 || r.HasMore || r.Truncated {
				t.Errorf("%s offset %d: a search that finds nothing: %+v", sortBy, offset, r)
			}
		}
	}
}

// Whatever the page size, going through every page shows every message once, and every page says the same total.
func TestEveryPageSaysTheSameTotalAndThePagesAddUpToIt(t *testing.T) {
	d := openIT(t)
	seedInvoices(t, d, 11)
	ctx := context.Background()
	for _, shape := range shapes {
		for _, size := range []int{1, 2, 3, 4, 5, 10, 11, 12} {
			seen := map[string]bool{}
			total := int64(-1)
			for offset := 0; ; offset += size {
				r, err := d.Search(ctx, model.SearchParams{Query: shape.query, Sort: shape.sort, Limit: size, Offset: offset, Scope: model.AllMail()})
				if err != nil {
					t.Fatal(err)
				}
				if total >= 0 && r.Total != total {
					t.Errorf("%s size %d offset %d: total %d after %d", shape.name, size, offset, r.Total, total)
				}
				total = r.Total
				for _, h := range r.Hits {
					if seen[h.Subject] {
						t.Errorf("%s size %d: %s is on two pages", shape.name, size, h.Subject)
					}
					seen[h.Subject] = true
				}
				if !r.HasMore {
					break
				}
			}
			if total != 11 || len(seen) != 11 {
				t.Errorf("%s size %d: total %d, and the pages hold %d messages; want 11", shape.name, size, total, len(seen))
			}
		}
	}
}

// How many messages a person's search found counts their mail only: the number must never say how much mail there is that
// they may not see. The page that says it by itself and the statement that counts are both tried (a page of one message
// has more behind it, and an offset beyond the end is a page without results).
func TestTheTotalCountsInsideTheScope(t *testing.T) {
	d := openIT(t)
	seedPeople(t, d) // four messages that hold the word "invoice"; who may see which is in seedPeople
	ctx := context.Background()
	cases := []struct {
		who   string
		scope model.Scope
		total int64
	}{
		{"the owner", model.AllMail(), 4},
		{"a recipient (To)", model.MailOf("una@example.com"), 2},
		{"a recipient in Bcc, and the recipient of a sent mail", model.MailOf("cleo@example.com"), 2},
		{"the sender", model.MailOf("jane@example.com"), 1},
		{"somebody else", model.MailOf("stranger@example.com"), 0},
		{"nobody is asking", model.Scope{}, 0},
	}
	for _, c := range cases {
		for _, shape := range shapes {
			for _, offset := range []int{0, 1, 5} { // the first page, the second, and one beyond the end
				r, err := d.Search(ctx, model.SearchParams{Query: shape.query, Sort: shape.sort, Limit: 1, Offset: offset, Scope: c.scope})
				if err != nil {
					t.Fatal(err)
				}
				if r.Total != c.total {
					t.Errorf("%s (%s, offset %d): total %d, want %d", c.who, shape.name, offset, r.Total, c.total)
				}
			}
		}
	}
}

// A search by relevance ranks the newest matches only, so it has that many messages and pages, and says so (Truncated); the
// same words by date have all of them.
func TestTheTotalOfASearchByRelevanceIsWhatWasRanked(t *testing.T) {
	d := openIT(t)
	seedInvoices(t, d, 7)
	d.maxCandidates = 3
	ctx := context.Background()
	for _, c := range []struct {
		offset, hits int
		more         bool
	}{{0, 2, true}, {2, 1, false}, {4, 0, false}, {40, 0, false}} { // the last of the ranked ones is a page of one
		r, err := d.Search(ctx, model.SearchParams{Query: "invoice", Limit: 2, Offset: c.offset, Scope: model.AllMail()})
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Hits) != c.hits || r.HasMore != c.more || r.Total != 3 || !r.Truncated {
			t.Errorf("offset %d: %d hits, more=%v, total %d, truncated=%v; want %d hits, more=%v, total 3, truncated",
				c.offset, len(r.Hits), r.HasMore, r.Total, r.Truncated, c.hits, c.more)
		}
	}
	// by date there is no limit, and so no truncation
	for _, offset := range []int{0, 4, 40} {
		r, err := d.Search(ctx, model.SearchParams{Query: "invoice", Sort: "date", Limit: 2, Offset: offset, Scope: model.AllMail()})
		if err != nil {
			t.Fatal(err)
		}
		if r.Total != 7 || r.Truncated {
			t.Errorf("by date, offset %d: total %d truncated=%v; want 7, not truncated", offset, r.Total, r.Truncated)
		}
	}
	// exactly as many matches as candidates is the same as more: the ranking cannot say which of the two it is
	d.maxCandidates = 7
	if r, err := d.Search(ctx, model.SearchParams{Query: "invoice", Limit: 2, Scope: model.AllMail()}); err != nil || r.Total != 7 || !r.Truncated {
		t.Errorf("as many matches as candidates: %+v %v", r, err)
	}
	d.maxCandidates = 8
	if r, err := d.Search(ctx, model.SearchParams{Query: "invoice", Limit: 2, Scope: model.AllMail()}); err != nil || r.Total != 7 || r.Truncated {
		t.Errorf("fewer matches than candidates: %+v %v", r, err)
	}
}

// The total follows every filter of the search, like the results do.
func TestTheTotalFollowsEveryFilter(t *testing.T) {
	d := openIT(t)
	ctx := context.Background()
	mk := func(entry, folder, from string, at time.Time, attach, unread bool) model.Message {
		m := withPeople(entry, folder, "Invoice "+entry, "The invoice of "+entry+".", from, rcpt(model.RcptTo, "Una", "una@example.com"))
		m.ReceivedAt, m.HasAttachments, m.Unread = at, attach, unread
		if attach {
			m.AttachmentNames = entry + ".pdf"
		}
		return m
	}
	err := d.Upsert(ctx, []model.Message{
		mk("A", `box\Inbox`, "jane@example.com", day(11, 1), true, true),
		mk("B", `box\Inbox`, "jane@example.com", day(11, 10), false, true),
		mk("C", `box\Inbox\Social`, "ben@example.com", day(11, 20), true, false),
		mk("D", `box\Sent`, "jane@example.com", day(11, 25), false, false),
		mk("E", `box\Sent`, "dave@example.com", day(12, 2), true, true),
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		p    model.SearchParams
		want int64
	}{
		{"nothing", model.SearchParams{}, 5},
		{"the words", model.SearchParams{Query: "invoice"}, 5},
		{"other words", model.SearchParams{Query: "nonexistentword"}, 0},
		{"from", model.SearchParams{From: "jane"}, 3},
		{"since", model.SearchParams{Since: day(11, 10)}, 4},
		{"until", model.SearchParams{Until: day(11, 20)}, 2}, // before the day, as the page asks it
		{"a folder and the ones below it", model.SearchParams{Folder: `box\Inbox`}, 3},
		{"another folder", model.SearchParams{Folder: `box\Sent`}, 2},
		{"attachments", model.SearchParams{Attachments: true}, 3},
		{"unread", model.SearchParams{Unread: true}, 3},
		{"all of them together", model.SearchParams{Query: "invoice", From: "jane", Since: day(11, 5), Folder: `box`, Attachments: false, Unread: true}, 1},
	}
	for _, c := range cases {
		for _, sortBy := range []string{"relevance", "date"} {
			p := c.p
			p.Sort, p.Limit, p.Scope = sortBy, 1, model.AllMail() // a page of one: the count has to say the rest
			r, err := d.Search(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if r.Total != c.want {
				t.Errorf("%s (%s): total %d, want %d", c.name, sortBy, r.Total, c.want)
			}
			// and a page after the end says the same without any hit
			p.Offset = 20
			if r, err = d.Search(ctx, p); err != nil || len(r.Hits) != 0 || r.Total != c.want {
				t.Errorf("%s (%s) beyond the end: %d hits, total %d, want 0 hits, total %d (%v)", c.name, sortBy, len(r.Hits), r.Total, c.want, err)
			}
		}
	}
}
