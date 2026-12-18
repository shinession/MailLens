package web

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io/fs"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"maillens/internal/access"
	"maillens/internal/i18n"
	"maillens/internal/model"
	"maillens/internal/store"
)

// ---- JSON ----

type hitDTO struct {
	ID             int64  `json:"id"`
	Subject        string `json:"subject"`
	SenderName     string `json:"sender_name"`
	SenderEmail    string `json:"sender_email"`
	ReceivedAt     string `json:"received_at"`
	Folder         string `json:"folder"`
	HasAttachments bool   `json:"has_attachments"`
	SizeBytes      int64  `json:"size_bytes"`
	SnippetHTML    string `json:"snippet_html"`
	// SenderEE is the employee code of the sender when the accounts know the address: the photo is there.
	SenderEE string `json:"sender_ee,omitempty"`
	// Unread is the read state in Outlook, which is the owner's: only the owner of the mailbox is told.
	Unread bool `json:"unread,omitempty"`
	// Role is what the person who asks is in the message: "sender" (they sent it), "to", "cc", "bcc", or "named" (it is about
	// them, and the lists of recipients do not say how). It is absent when they are none of these, and for a person whose
	// account has no address to compare with.
	Role string `json:"role,omitempty"`
	// Mailbox is the name of the mailbox the message comes from, on a page of a register, when it is not the person's own
	// and they can see more than one mailbox.
	Mailbox string `json:"mailbox,omitempty"`
	// Shareable says that the person may share the message (it is in a mailbox of theirs that can hold shares), and Shared,
	// for them, that it is shared with somebody. SharedBy is, for anybody else, the name of the owner who shared it with them.
	Shareable bool   `json:"shareable,omitempty"`
	Shared    bool   `json:"shared,omitempty"`
	SharedBy  string `json:"shared_by,omitempty"`
}

type searchResponse struct {
	Hits []hitDTO `json:"hits"`
	Page int      `json:"page"`
	// Total is how many messages the search found in all, and Pages how many pages they fill (0 when there are none): the
	// page shows both, and jumps to a page by its number. A search by relevance ranks the newest matches only (Truncated),
	// so Total and Pages count what can be paged through, not every match.
	Total     int64 `json:"total"`
	Pages     int   `json:"pages"`
	HasMore   bool  `json:"has_more"`
	Truncated bool  `json:"truncated"`
	TookMS    int64 `json:"took_ms"`
}

type messageDTO struct {
	ID             int64  `json:"id"`
	Subject        string `json:"subject"`
	SenderName     string `json:"sender_name"`
	SenderEmail    string `json:"sender_email"`
	To             string `json:"to"`
	Cc             string `json:"cc"`
	Bcc            string `json:"bcc,omitempty"` // the owner sees the names; somebody who was in the list sees their own address
	ReceivedAt     string `json:"received_at"`
	Folder         string `json:"folder"`
	HasAttachments bool   `json:"has_attachments"`
	Attachments    string `json:"attachments"` // the names, as the search sees them
	SizeBytes      int64  `json:"size_bytes"`
	Body           string `json:"body"`
	BodyCut        bool   `json:"body_cut"` // the stored body was cut at sync time, or is cut for this view
	FetchFailed    bool   `json:"fetch_failed"`
	FetchError     string `json:"fetch_error,omitempty"` // what went wrong in Outlook: for the owner only
	// OpenOutlook says that the message can be opened in the Outlook of this computer (POST {base}/api/message/{id}/open): it is
	// the owner's Outlook, and the window opens on the screen of the computer that runs this program, so it is offered to the owner
	// when the page is open on that computer.
	OpenOutlook bool `json:"open_outlook,omitempty"`

	// The people of the message as the page shows them. To and Cc are what everybody who can see the message got; the Bcc
	// list is the owner's (the owner sees all of it, anybody else only themselves). The text fields above stay as they were.
	Sender  personDTO   `json:"sender"`
	ToList  []personDTO `json:"to_list"`
	CcList  []personDTO `json:"cc_list"`
	BccList []personDTO `json:"bcc_list"`
	// Unread is the read state in Outlook, which is the owner's: only the owner of the mailbox is told.
	Unread bool `json:"unread,omitempty"`
	// HTMLURL is where the message is shown as it looked in Outlook (a document for a frame of its own, see messageHTML);
	// empty when the index holds no layout of it and the text is all there is.
	HTMLURL string `json:"html_url,omitempty"`

	// AttachmentFiles are the attachments with what became of them; URL is there when the file can be downloaded here.
	AttachmentFiles []attachmentDTO `json:"attachment_files"`
	// Mailbox is the name of the mailbox of the message, as in hitDTO.
	Mailbox string `json:"mailbox,omitempty"`
	// Shareable and SharedBy are as in hitDTO; Shares are the shares of the message, for the person who may share it.
	Shareable bool       `json:"shareable,omitempty"`
	Shares    []shareDTO `json:"shares,omitempty"`
	SharedBy  string     `json:"shared_by,omitempty"`
}

type attachmentDTO struct {
	Position  int    `json:"position"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	State     string `json:"state"` // saved, skipped_type, skipped_size, link or error
	URL       string `json:"url,omitempty"`
	// Open says what a click on the name does instead of a download: "excel", "word" or "powerpoint" open the file in that
	// program (OpenURL is where to ask for the link, see officeLink), "pdf" shows it in a tab of the browser (OpenURL is the
	// address of that). Empty: the click is the download. Only a file that can be downloaded has it.
	Open    string `json:"open,omitempty"`
	OpenURL string `json:"open_url,omitempty"`
}

// statusDTO is the state of the index, for the owner of the mailbox.
type statusDTO struct {
	Admin         bool    `json:"admin"` // always true here
	Visible       int64   `json:"visible"`
	Messages      int64   `json:"messages"`
	Oldest        string  `json:"oldest"`
	Newest        string  `json:"newest"`
	DBSizeBytes   int64   `json:"db_size_bytes"`
	ServerVersion string  `json:"server_version"`
	LastRun       *runDTO `json:"last_run"`
	Mailbox       string  `json:"mailbox"`
	// RecipientsPending is how many messages still wait for their recipients to be read: until then people see less mail.
	RecipientsPending int64 `json:"recipients_pending"`
	// ContentPending is how many messages still wait for their layout and pictures to be read: until then they show as text.
	ContentPending int64 `json:"content_pending"`

	Attachments *attachmentStatsDTO `json:"attachments"`
	Sync        *syncDTO            `json:"sync"` // the background sync of this process; absent when the page does not know
	// Mailboxes are the mailboxes of the register that the person owns, with their mode, which they may change here; absent
	// on a page of one mailbox. Number is the one the figures above describe.
	Mailboxes []mailboxDTO `json:"mailboxes,omitempty"`
	Number    int          `json:"number,omitempty"`
}

// mailboxDTO is a mailbox of the register that the person owns.
type mailboxDTO struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Mode   string `json:"mode"` // shared or private
}

// personStatusDTO is all that anybody else learns about the index: how much of it they can see.
type personStatusDTO struct {
	Admin   bool  `json:"admin"` // always false here
	Visible int64 `json:"visible"`
}

type attachmentStatsDTO struct {
	Files    int64 `json:"files"`
	Bytes    int64 `json:"bytes"`
	Pending  int64 `json:"pending"`  // messages whose attachments are not saved yet
	Download bool  `json:"download"` // this process can hand the files out
}

type syncDTO struct {
	Enabled      bool   `json:"enabled"`
	State        string `json:"state"`
	Detail       string `json:"detail"`
	Since        string `json:"since"`
	LastFinished string `json:"last_finished"`
	Next         string `json:"next"`
}

type runDTO struct {
	FinishedAt string `json:"finished_at"`
	Added      int    `json:"added"`
	Updated    int    `json:"updated"`
	Moved      int    `json:"moved"`
	Deleted    int    `json:"deleted"`
	Failed     int    `json:"failed"`
	Note       string `json:"note"`
}

type folderDTO struct {
	Path  string `json:"path"`
	Count int64  `json:"count"`
}

func rfc3339(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiError answers with a JSON error whose text is in the language of the request (the catalog key is err.<key>).
func apiError(w http.ResponseWriter, r *http.Request, status int, code, key string) {
	writeJSON(w, status, map[string]string{"error": i18n.T(r.Context(), key, nil), "code": code})
}

// SnippetHTML turns the snippet of a hit into HTML: everything is escaped, only the match markers become <mark>.
func SnippetHTML(raw string) string {
	raw = strings.Join(strings.Fields(raw), " ")
	esc := html.EscapeString(raw)
	esc = strings.ReplaceAll(esc, model.MarkStart, "<mark>")
	return strings.ReplaceAll(esc, model.MarkEnd, "</mark>")
}

// scopeKey names a scope for the caches: the answer for the owner is not the answer for somebody else. Every address
// goes in with its length and the list is sorted, so two different scopes never share a key whatever characters an
// address holds, and the same scope always gets the same one.
func scopeKey(sc model.Scope) string {
	if sc.Mailboxes != nil { // a page of a register: the scope in every mailbox, by number
		numbers := make([]int, 0, len(sc.Mailboxes))
		for n := range sc.Mailboxes {
			numbers = append(numbers, n)
		}
		slices.Sort(numbers)
		var b strings.Builder
		b.WriteString("r:")
		if sc.All { // never made by the resolver; a reader that looks at All must not share an answer with one that does not
			b.WriteString("*:")
		}
		for _, n := range numbers {
			inner := sc.Mailboxes[n]
			inner.Mailboxes = nil // a scope in a mailbox has no mailboxes of its own
			k := scopeKey(inner)
			b.WriteString(strconv.Itoa(n))
			b.WriteByte('=')
			b.WriteString(strconv.Itoa(len(k)))
			b.WriteByte(':')
			b.WriteString(k)
			b.WriteByte(';')
		}
		return b.String()
	}
	if sc.All {
		return "*"
	}
	if sc.Whole { // all mail of the mailbox, as a person it is shared with: "w" starts no other key
		return "w"
	}
	addrs := sc.Matchable()
	slices.Sort(addrs)
	var b strings.Builder
	b.WriteString("u:")
	for _, a := range addrs {
		b.WriteString(strconv.Itoa(len(a)))
		b.WriteByte(':')
		b.WriteString(a)
		b.WriteByte(';')
	}
	if keys := sc.SharedKeys(); len(keys) > 0 { // the keys of the shares: "s:" cannot start an address with its length
		slices.Sort(keys)
		b.WriteString("s:")
		for _, k := range keys {
			b.WriteString(strconv.Itoa(len(k)))
			b.WriteByte(':')
			b.WriteString(k)
			b.WriteByte(';')
		}
	}
	return b.String()
}

// seenKey is the key of a cache of what a person can see: their scope, and the changes of shares made on this page.
func (s *Server) seenKey(sc model.Scope) string {
	return scopeKey(sc) + "#" + strconv.FormatInt(s.shareGen.Load(), 10)
}

// fail logs the real error and tells the browser only that something went wrong: database messages can name tables,
// users and hosts. The log says who asked and what for, never what they typed.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, who access.Principal, what string, err error) {
	if r.Context().Err() != nil {
		return // the browser went away
	}
	s.log.Error("web request failed", "what", what, "ee", who.EE, "error", err)
	apiError(w, r, http.StatusInternalServerError, "failed", "err.failed")
}

// ---- handlers ----

func (s *Server) apiSearch(w http.ResponseWriter, r *http.Request, who access.Principal) {
	q := r.URL.Query()
	p := model.SearchParams{
		Query:       strings.TrimSpace(q.Get("q")),
		From:        strings.TrimSpace(q.Get("from")),
		Folder:      strings.TrimSpace(q.Get("folder")),
		Attachments: q.Get("attach") == "1",
		Sort:        "relevance",
		Scope:       who.Scope(),
		// the read state is the owner's: asked by anybody else it is not even looked at, so nobody learns from the answer
		// which of their mail the owner has read
		Unread: who.Admin && q.Get("unread") == "1",
		Me:     meOf(who),
	}
	if q.Get("sort") == "date" {
		p.Sort = "date"
	}
	if utf8.RuneCountInString(p.Query) > maxQueryChars {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.query_too_long")
		return
	}
	if utf8.RuneCountInString(p.From) > maxFieldChars || utf8.RuneCountInString(p.Folder) > maxFieldChars {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.filter_too_long")
		return
	}
	var err error
	if p.Since, err = parseDay(q.Get("since"), 0); err != nil {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_since")
		return
	}
	if p.Until, err = parseDay(q.Get("until"), 1); err != nil { // the day itself is included
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_until")
		return
	}
	page := 1
	if v := q.Get("page"); v != "" {
		if page, err = strconv.Atoi(v); err != nil || page < 1 || page > maxPage {
			apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_page")
			return
		}
	}
	if p.Scope.Nothing() { // somebody whose account has no e-mail address: there is nothing to look in
		writeJSON(w, http.StatusOK, searchResponse{Hits: []hitDTO{}, Page: page})
		return
	}
	p.Limit = s.opt.PageSize
	p.Offset = (page - 1) * s.opt.PageSize

	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res, err := s.reader.Search(ctx, p)
	if err != nil {
		s.fail(w, r, who, "search", err)
		return
	}
	out := searchResponse{Hits: make([]hitDTO, 0, len(res.Hits)), Page: page, HasMore: res.HasMore, Truncated: res.Truncated, TookMS: res.Took.Milliseconds()}
	out.Total, out.Pages = pagesOf(res.Total, page, s.opt.PageSize, len(res.Hits), res.HasMore)
	senders := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		senders = append(senders, h.SenderEmail)
	}
	codes := s.photoCodes(ctx, who, senders)
	labels := s.mailboxLabels(ctx, who)
	var info map[int]boxEntry
	var sharers map[int]string
	if s.opt.Register != nil {
		info = s.boxInfo(ctx)
		var from []int
		for _, h := range res.Hits {
			if !h.Own && h.Shared && !slices.Contains(from, h.Mailbox) {
				from = append(from, h.Mailbox)
			}
		}
		sharers = s.sharerNames(ctx, who, from)
	}
	for _, h := range res.Hits {
		d := hitDTO{
			ID: h.ID, Subject: h.Subject, SenderName: h.SenderName, SenderEmail: h.SenderEmail,
			ReceivedAt: rfc3339(h.ReceivedAt), Folder: h.FolderPath, HasAttachments: h.HasAttachments,
			SizeBytes: h.SizeBytes, SnippetHTML: SnippetHTML(h.Snippet),
			SenderEE: person(codes, "", h.SenderEmail).EE, Unread: h.Own && h.Unread, Role: h.Role,
		}
		switch {
		case h.Own:
			d.Shareable, d.Shared = info[h.Mailbox].shares, h.Shared
		case h.Shared:
			d.SharedBy = sharers[h.Mailbox]
			fallthrough
		default:
			d.Mailbox = labels[h.Mailbox]
		}
		out.Hits = append(out.Hits, d)
	}
	writeJSON(w, http.StatusOK, out)
}

// pagesOf turns what the store counted into the figures of the response: how many messages the search found and how many
// pages of size they fill. The page that was served is the truth where it disagrees with the count (they come from different
// statements, and a sync may add mail between them): a page that has results exists, and one that has more behind it is not
// the last. A page that lies beyond the end has no results and says how many pages there are, so that the browser can go to
// the last one.
func pagesOf(total int64, page, size, shown int, more bool) (int64, int) {
	if seen := int64(page-1)*int64(size) + int64(shown); shown > 0 && total < seen {
		total = seen // a page without results says nothing about how far the results reach
	}
	if end := int64(page) * int64(size); more && total <= end {
		total = end + 1
	}
	return total, int((total + int64(size) - 1) / int64(size))
}

// meOf is the address that says what a person is in a message (the sender, in To, in Cc, in Bcc): the address of their
// account, when it is one. Nobody else's address is ever looked for, and it decides nothing about what the person may see.
func meOf(who access.Principal) []string {
	if !who.HasAddress() {
		return nil
	}
	return []string{model.NormalizeAddress(who.Email)}
}

// parseDay reads a date typed as YYYY-MM-DD in the local time zone, plus addDays; empty is no limit.
func parseDay(s string, addDays int) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, err
	}
	return t.AddDate(0, 0, addDays), nil
}

// visibleBcc is the part of the Bcc list that a person may see. The owner of the mailbox sees the names. Anybody else
// sees at most their own address, and only when they were in the list: whoever else was in it stays unknown to them.
func visibleBcc(who access.Principal, m model.Message) string {
	if who.Admin {
		return m.BccNames
	}
	if !who.HasAddress() {
		return ""
	}
	mine := model.NormalizeAddress(who.Email)
	for _, a := range m.BccAddrs {
		if model.NormalizeAddress(a) == mine {
			return strings.TrimSpace(who.Email)
		}
	}
	return ""
}

func (s *Server) apiMessage(w http.ResponseWriter, r *http.Request, who access.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_id")
		return
	}
	scope := who.Scope()
	if scope.Nothing() {
		apiError(w, r, http.StatusNotFound, "not_found", "err.msg_not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	m, err := s.reader.Message(ctx, id, scope)
	if errors.Is(err, store.ErrNotFound) { // a message that does not exist and one that is not theirs look the same
		apiError(w, r, http.StatusNotFound, "not_found", "err.msg_not_found")
		return
	}
	if err != nil {
		s.fail(w, r, who, "message", err)
		return
	}
	// what only the owner of the mailbox of the message sees (the Bcc list, the read state, why it could not be read, the
	// button for Outlook) follows the mailbox: the person decides for it as its owner or not
	owner := asOwnerOf(who, m)
	body, cut := m.Body, m.BodyTruncated
	if len(body) > viewMaxBytes {
		body = strings.ToValidUTF8(body[:viewMaxBytes], "")
		cut = true
	}
	to, cc, bcc, addrs := recipientLists(owner, m)
	codes := s.photoCodes(ctx, who, append([]string{m.SenderEmail}, addrs...))
	for _, list := range [][]personDTO{to, cc, bcc} {
		for i := range list {
			list[i] = person(codes, list[i].Name, list[i].Email)
		}
	}
	out := messageDTO{
		ID: m.ID, Subject: m.Subject, SenderName: m.SenderName, SenderEmail: m.SenderEmail,
		To: m.ToNames, Cc: m.CcNames, Bcc: visibleBcc(owner, m), ReceivedAt: rfc3339(m.ReceivedAt), Folder: m.FolderPath,
		HasAttachments: m.HasAttachments, Attachments: m.AttachmentNames, SizeBytes: m.SizeBytes,
		Body: body, BodyCut: cut, FetchFailed: m.FetchError != "",
		AttachmentFiles: s.attachmentFiles(ctx, who, m),
		Sender:          person(codes, m.SenderName, m.SenderEmail), ToList: to, CcList: cc, BccList: bcc,
		Unread: owner.Admin && m.Unread,
	}
	if m.HasHTML {
		out.HTMLURL = s.base + "/api/message/" + strconv.FormatInt(m.ID, 10) + "/html"
	}
	if !m.Own {
		out.Mailbox = s.mailboxLabels(ctx, who)[m.Mailbox]
	}
	if s.opt.Register != nil {
		switch {
		case m.Own && s.boxInfo(ctx)[m.Mailbox].shares:
			out.Shareable = true
			shares, err := s.opt.Register.SharesOf(ctx, scope, m.ID)
			if err != nil {
				s.fail(w, r, who, "the shares of a message", err)
				return
			}
			out.Shares = shareDTOs(shares, s.sharePeople(ctx, who, shares))
		case !m.Own && m.Shared:
			out.SharedBy = s.sharerNames(ctx, who, []int{m.Mailbox})[m.Mailbox]
		}
	}
	if owner.Admin {
		out.FetchError = m.FetchError
		if s.opt.OpenMessage != nil && m.EntryID != "" && m.Mailbox == s.home() {
			if out.OpenOutlook = s.fromThisComputer(r); !out.OpenOutlook {
				s.noteNotHere(r)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// attachmentFiles lists the attachments of a message with what became of them. A failure to read them is not worth
// failing the message: the names are in the message anyway.
func (s *Server) attachmentFiles(ctx context.Context, who access.Principal, m model.Message) []attachmentDTO {
	out := []attachmentDTO{}
	if !m.HasAttachments {
		return out
	}
	refs, err := s.reader.MessageAttachments(ctx, m.ID, who.Scope())
	if err != nil {
		s.log.Error("web request failed", "what", "attachments of a message", "ee", who.EE, "message_id", m.ID, "error", err)
		return out
	}
	files := s.files(m.Mailbox)
	for _, a := range refs {
		d := attachmentDTO{Position: a.Position, Name: a.FileName, SizeBytes: a.Size, State: a.State}
		if a.UID != "" && files != nil {
			if _, there := files.Size(a.UID); there {
				d.URL = s.base + "/attachment/" + strconv.FormatInt(m.ID, 10) + "/" + strconv.Itoa(a.Position)
				d.Open, d.OpenURL = s.openWith(m.ID, a.Position, a.FileName, d.URL)
			}
		}
		out = append(out, d)
	}
	return out
}

// downloadName makes the name of an attachment fit for the header of a download: no control characters, no path.
func downloadName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f:
		case strings.ContainsRune(`\/:*?"<>|`, r):
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "attachment"
	}
	return out
}

// attachment hands out the saved file of an attachment of a message the person may see. It is sent as a download, which is
// never shown by the browser; the one exception is a PDF file that the page asks to show (inline=1): it is sent as a PDF, for
// the viewer of the browser, when it starts like one. Whatever else a file is called, it stays a download.
func (s *Server) attachment(w http.ResponseWriter, r *http.Request, who access.Principal) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	pos, err2 := strconv.Atoi(r.PathValue("pos"))
	if err != nil || err2 != nil || id < 1 || pos < 1 {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_attachment")
		return
	}
	number, _ := model.SplitID(id)
	files := s.files(number)
	if files == nil {
		apiError(w, r, http.StatusNotFound, "not_found", "err.attachments_off")
		return
	}
	scope := who.Scope()
	if scope.Nothing() {
		apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	refs, err := s.reader.MessageAttachments(ctx, id, scope) // empty for a message that is not theirs
	if err != nil {
		s.fail(w, r, who, "attachment", err)
		return
	}
	for _, a := range refs {
		if a.Position != pos {
			continue
		}
		if a.UID == "" {
			apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_not_saved")
			return
		}
		f, err := files.File(a.UID)
		if errors.Is(err, fs.ErrNotExist) {
			apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_file_missing")
			return
		}
		if err != nil {
			s.fail(w, r, who, "attachment", err)
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			s.fail(w, r, who, "attachment", err)
			return
		}
		h := w.Header()
		if r.URL.Query().Get("inline") == "1" && fileType(a.FileName) == "pdf" && looksLikePDF(f) {
			h.Set("Content-Type", "application/pdf")
			if cd := mime.FormatMediaType("inline", map[string]string{"filename": downloadName(a.FileName)}); cd != "" {
				h.Set("Content-Disposition", cd)
			}
			http.ServeContent(w, r, "", fi.ModTime(), f)
			return
		}
		h.Set("Content-Type", "application/octet-stream")
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": downloadName(a.FileName)}); cd != "" {
			h.Set("Content-Disposition", cd)
		} else {
			h.Set("Content-Disposition", "attachment")
		}
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return
	}
	apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_not_found")
}

// apiStatus tells the owner of the mailbox about the index, and anybody else only how many messages they can see.
func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request, who access.Principal) {
	now := s.opt.Now()
	if !who.Admin {
		scope := who.Scope()
		n := int64(0)
		if !scope.Nothing() {
			var err error
			n, err = s.counts.get(s.seenKey(scope), now, func() (int64, error) {
				ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
				defer cancel()
				return s.reader.Count(ctx, scope)
			})
			if err != nil {
				s.fail(w, r, who, "status", err)
				return
			}
		}
		writeJSON(w, http.StatusOK, personStatusDTO{Visible: n})
		return
	}
	// the owner of one mailbox of a register is not the owner of another: the cache is per scope there
	key := "*"
	if s.opt.Register != nil {
		key = scopeKey(who.Scope())
	}
	st, err := s.status.get(key, now, func() (model.Status, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		return s.reader.Status(ctx, who.Scope())
	})
	if err != nil {
		s.fail(w, r, who, "status", err)
		return
	}
	out := statusDTO{
		Admin: true, Visible: st.Messages, Messages: st.Messages, Oldest: rfc3339(st.Oldest), Newest: rfc3339(st.Newest),
		DBSizeBytes: st.DBSizeBytes, ServerVersion: st.ServerVersion, Mailbox: st.Mailbox, RecipientsPending: st.RecipientsPending,
		ContentPending: st.ContentPending,
	}
	if lr := st.LastRun; lr != nil {
		out.LastRun = &runDTO{FinishedAt: rfc3339(lr.FinishedAt), Added: lr.Added, Updated: lr.Updated, Moved: lr.Moved, Deleted: lr.Deleted, Failed: lr.Failed, Note: lr.Note}
	}
	out.Attachments = &attachmentStatsDTO{Files: st.Attachments, Bytes: st.AttachmentBytes, Pending: st.AttachmentsPending, Download: s.files(st.Number) != nil}
	if s.opt.Register != nil {
		out.Number = st.Number
		out.Mailboxes = s.ownedMailboxes(r.Context(), who)
	}
	if s.opt.Activity != nil && st.Number == s.home() { // live, not from the cache: it says what happens now
		a := s.opt.Activity()
		out.Sync = &syncDTO{Enabled: a.Enabled, State: a.State, Detail: a.Detail, Since: rfc3339(a.Since), LastFinished: rfc3339(a.LastFinished), Next: rfc3339(a.Next)}
	}
	writeJSON(w, http.StatusOK, out)
}

// apiFolders lists the folders that hold mail the person may see, with the number of those messages.
func (s *Server) apiFolders(w http.ResponseWriter, r *http.Request, who access.Principal) {
	scope := who.Scope()
	if scope.Nothing() {
		writeJSON(w, http.StatusOK, []folderDTO{})
		return
	}
	fs, err := s.folders.get(s.seenKey(scope), s.opt.Now(), func() ([]model.FolderCount, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		return s.reader.Folders(ctx, scope)
	})
	if err != nil {
		s.fail(w, r, who, "folders", err)
		return
	}
	out := make([]folderDTO, 0, len(fs))
	for _, f := range fs {
		out = append(out, folderDTO{Path: f.Path, Count: f.Count})
	}
	writeJSON(w, http.StatusOK, out)
}
