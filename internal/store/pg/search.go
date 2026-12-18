package pg

import (
	"context"
	"strconv"
	"strings"
	"time"

	"maillens/internal/model"
)

// headlineOpts makes ts_headline wrap every match in the control characters model.MarkStart and model.MarkEnd; the
// web page turns them into <mark> after escaping the text.
const headlineOpts = "StartSel=" + model.MarkStart + ",StopSel=" + model.MarkEnd +
	`,MaxWords=40,MinWords=15,MaxFragments=2,FragmentDelimiter=" ... "`

// escapeLike escapes the characters that mean something in a LIKE pattern, with "!" as the escape character.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "!", "!!")
	s = strings.ReplaceAll(s, "%", "!%")
	return strings.ReplaceAll(s, "_", "!_")
}

// roleCol is the column that says what the person with the addresses me (a placeholder with its type, "" for nobody) is in a
// message of the table with the given alias: the sender, the To list, the Cc list or the Bcc list, in that order, or only
// "named" when the people of the message include the person and the lists do not say how. Who a message went to is kept as
// JSON for the page ({"k":1,"n":name,"a":address}, k being 1 for To, 2 for Cc and 3 for Bcc) and, for the Bcc list, in
// bcc_addrs too. It says nothing about who may see the message: that is the scope, and the person only learns about
// themselves from it.
func roleCol(alias, me string) string {
	if me == "" {
		return `''::text`
	}
	in := func(kind string) string {
		return `EXISTS (SELECT 1 FROM jsonb_array_elements(` + alias + `.recipients) AS r WHERE r->>'k' = '` + kind + `' AND lower(r->>'a') = ANY(` + me + `))`
	}
	return `CASE
		WHEN lower(` + alias + `.sender_email) = ANY(` + me + `) THEN '` + model.RoleSender + `'
		WHEN ` + in("1") + ` THEN '` + model.RoleTo + `'
		WHEN ` + in("2") + ` THEN '` + model.RoleCc + `'
		WHEN ` + alias + `.bcc_addrs && ` + me + ` OR ` + in("3") + ` THEN '` + model.RoleBcc + `'
		WHEN ` + alias + `.people && ` + me + ` THEN '` + model.RoleNamed + `'
		ELSE '' END`
}

// hasQuery says whether a search has words to look for.
func hasQuery(p model.SearchParams) bool { return strings.TrimSpace(p.Query) != "" }

// byRelevance says whether a search is ranked by relevance: it has words, and the person did not ask for the newest first.
func byRelevance(p model.SearchParams) bool { return hasQuery(p) && p.Sort != "date" }

// searchWhere is the WHERE clause that says which messages a search matches, and the text search query that its words
// make (empty without words). arg adds an argument and returns its placeholder. Who may see the mail comes first: the
// condition is part of every statement that reads or counts the matches, the candidates of the ranking included, so that
// neither the results nor their number ever come from mail that is not the person's.
func searchWhere(schema string, p model.SearchParams, arg func(any) string) (where, tsq string) {
	var conds []string
	if c := scopeCond(p.Scope, schema, "m", arg); c != "" {
		conds = append(conds, c)
	}
	more, tsq := searchFilters(p, arg)
	return whereOf(append(conds, more...)...), tsq
}

// searchFilters are the conditions of what the person asked for (words, sender, time, folder, attachments, unread), without
// the scope, and the text search query of the words. A search of the mailboxes of a register (multi.go) puts the scope of
// each mailbox into its part of the statement and these on top.
func searchFilters(p model.SearchParams, arg func(any) string) (conds []string, tsq string) {
	if hasQuery(p) {
		tsq = "websearch_to_tsquery('english', " + arg(p.Query) + ")"
		conds = append(conds, "m.search @@ "+tsq)
	}
	if f := strings.TrimSpace(p.From); f != "" {
		a := arg("%" + escapeLike(f) + "%")
		conds = append(conds, "(m.sender_email ILIKE "+a+" ESCAPE '!' OR m.sender_name ILIKE "+a+" ESCAPE '!')")
	}
	if !p.Since.IsZero() {
		conds = append(conds, "m.received_at >= "+arg(p.Since.UTC()))
	}
	if !p.Until.IsZero() {
		conds = append(conds, "m.received_at < "+arg(p.Until.UTC()))
	}
	if f := strings.TrimSpace(p.Folder); f != "" {
		exact := arg(f)
		below := arg(escapeLike(f) + `\%`)
		conds = append(conds, "(m.folder_path = "+exact+" OR m.folder_path LIKE "+below+" ESCAPE '!')")
	}
	if p.Attachments {
		conds = append(conds, "m.has_attachments")
	}
	if p.Unread {
		conds = append(conds, "m.unread")
	}
	return conds, tsq
}

// buildCountSQL builds the statement that counts the messages that a search matches, and its arguments: the conditions of
// the search and nothing else. limit is the most it counts (0: no limit); a search by relevance ranks the newest maxCand
// matches only, so it counts that many at most, and the count stops there instead of going through every match.
func buildCountSQL(schema string, p model.SearchParams, limit int) (string, []any) {
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where, _ := searchWhere(schema, p, arg)
	from := `"` + schema + `".message m` + where
	if limit > 0 {
		return `SELECT count(*) FROM (SELECT 1 FROM ` + from + ` LIMIT ` + arg(limit) + `) c`, args
	}
	return `SELECT count(*) FROM ` + from, args
}

// buildSearchSQL builds the statement of one search and its arguments. Three shapes:
//
//   - a query sorted by relevance: the newest maxCand matches are ranked (ranking needs the whole text search column
//     of every candidate, so it is bounded), the best page is returned with a snippet;
//   - a query sorted by date: the matches are paged straight from the date index;
//   - no query: the newest messages that fit the filters.
//
// Every placeholder that appears in the statement has an argument and the other way round.
func buildSearchSQL(schema string, p model.SearchParams, maxCand int) (string, []any) {
	tbl := `"` + schema + `".message`
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}

	me := "" // the placeholder of the person's addresses, for what the person is in a message
	if addrs := (model.Scope{Addrs: p.Me}).Matchable(); len(addrs) > 0 {
		me = arg(addrs) + "::text[]"
	}

	where, tsq := searchWhere(schema, p, arg)

	cols := `m.id, m.subject, m.sender_name, m.sender_email, m.received_at, m.folder_path, m.has_attachments, m.size_bytes, m.entry_id, m.unread, ` +
		roleCol("m", me)
	const byDate = `m.received_at DESC NULLS LAST, m.id DESC`
	limit := arg(p.Limit + 1) // one more than the page, to know whether there is a next page
	offset := arg(p.Offset)

	switch {
	case byRelevance(p):
		capacity := arg(maxCand)
		opts := arg(headlineOpts)
		return `WITH cand AS MATERIALIZED (
	SELECT m.id FROM ` + tbl + ` m` + where + ` ORDER BY ` + byDate + ` LIMIT ` + capacity + `
), ranked AS (
	SELECT m.id, ts_rank_cd(m.search, ` + tsq + `, 1) AS rank
	FROM cand c JOIN ` + tbl + ` m ON m.id = c.id
	ORDER BY rank DESC, m.id DESC LIMIT ` + limit + ` OFFSET ` + offset + `
)
SELECT ` + cols + `, ts_headline('english', translate(left(m.body, 100000), '<>', '  '), ` + tsq + `, ` + opts + `) AS snippet,
	r.rank, (SELECT count(*) FROM cand) AS candidates
FROM ranked r JOIN ` + tbl + ` m ON m.id = r.id
ORDER BY r.rank DESC, m.id DESC`, args

	case hasQuery(p):
		opts := arg(headlineOpts)
		return `WITH page AS (
	SELECT m.id FROM ` + tbl + ` m` + where + ` ORDER BY ` + byDate + ` LIMIT ` + limit + ` OFFSET ` + offset + `
)
SELECT ` + cols + `, ts_headline('english', translate(left(m.body, 100000), '<>', '  '), ` + tsq + `, ` + opts + `) AS snippet,
	0::real AS rank, 0::bigint AS candidates
FROM page p JOIN ` + tbl + ` m ON m.id = p.id
ORDER BY ` + byDate, args

	default:
		// the page is chosen first and only then described: what the person is in each message is worked out for the
		// messages of the page, not for the ones that an offset skips
		return `WITH page AS (
	SELECT m.id FROM ` + tbl + ` m` + where + ` ORDER BY ` + byDate + ` LIMIT ` + limit + ` OFFSET ` + offset + `
)
SELECT ` + cols + `, left(m.body, 300) AS snippet, 0::real AS rank, 0::bigint AS candidates
FROM page p JOIN ` + tbl + ` m ON m.id = p.id
ORDER BY ` + byDate, args
	}
}

// pageTotal is the part of totalOf that needs no statement: the total when the page says it (count false), else the most a
// statement has to count (0: no limit).
func pageTotal(p model.SearchParams, hits int, more bool, candidates int64, maxCand int) (n int64, limit int, count bool) {
	rel := byRelevance(p)
	switch {
	case hits == 0 && p.Offset == 0:
		return 0, 0, false
	case rel && hits > 0:
		return candidates, 0, false
	case !rel && hits > 0 && !more:
		return int64(p.Offset + hits), 0, false
	}
	if rel { // a search by relevance has the candidates it ranks, and no more
		limit = maxCand
	}
	return 0, limit, true
}

// Search runs one search.
func (d *DB) Search(ctx context.Context, p model.SearchParams) (model.SearchResult, error) {
	start := time.Now()
	if p.Scope.Nothing() { // nothing to find, whatever is asked
		return model.SearchResult{Took: time.Since(start)}, nil
	}
	if p.Limit < 1 {
		p.Limit = 50
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	sql, args := buildSearchSQL(d.schema, p, d.maxCandidates)
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return model.SearchResult{}, err
	}
	defer rows.Close()

	var res model.SearchResult
	var candidates int64
	for rows.Next() {
		var h model.Hit
		var received *time.Time
		var rank float32
		if err := rows.Scan(&h.ID, &h.Subject, &h.SenderName, &h.SenderEmail, &received, &h.FolderPath,
			&h.HasAttachments, &h.SizeBytes, &h.EntryID, &h.Unread, &h.Role, &h.Snippet, &rank, &candidates); err != nil {
			return model.SearchResult{}, err
		}
		if received != nil {
			h.ReceivedAt = received.UTC()
		}
		h.Rank = float64(rank)
		h.Own = p.Scope.Mailboxes == nil && p.Scope.All
		res.Hits = append(res.Hits, h)
	}
	if err := rows.Err(); err != nil {
		return model.SearchResult{}, err
	}
	rows.Close() // the connection goes back to the pool before the count asks for one
	if len(res.Hits) > p.Limit {
		res.Hits = res.Hits[:p.Limit]
		res.HasMore = true
	}
	if res.Total, err = d.totalOf(ctx, p, len(res.Hits), res.HasMore, candidates); err != nil {
		return model.SearchResult{}, err
	}
	res.Truncated = byRelevance(p) && res.Total >= int64(d.maxCandidates)
	res.Took = time.Since(start)
	return res, nil
}

// totalOf says how many messages a search has in all. The page often says it itself, and then nothing is counted: a search
// that found nothing, the page that holds the end of the results, and a search by relevance, whose rows all carry the number
// of candidates that were ranked. A statement counts only when more pages follow, or when the page lies beyond the end (a
// stale link, or a mailbox that shrank since): that is the one case where the answer has to be more than the page.
// hits and more describe the page that was read.
func (d *DB) totalOf(ctx context.Context, p model.SearchParams, hits int, more bool, candidates int64) (int64, error) {
	n, limit, count := pageTotal(p, hits, more, candidates, d.maxCandidates)
	if !count {
		return n, nil
	}
	sql, args := buildCountSQL(d.schema, p, limit)
	if err := d.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}
