package web

import (
	"context"
	"encoding/json"
	"errors"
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
	"maillens/internal/store/pg"
)

// On a page of a register the owner of a mailbox can share single messages of it with named people or with everybody who
// signs in (docs/mailboxes.md). The page asks for it from the list of results (several at once) or from the message, and
// lists what is shared in a dialog of its own, where a share can be taken back. Everything that changes a share must come
// from the script of the page, and only the owner of the mailbox of a message may share it. The log names the employee
// code of the owner and counts; never an address or a subject.

// shareDTO is one share of a message, for its owner.
type shareDTO struct {
	Everyone bool   `json:"everyone,omitempty"` // shared with everybody who signs in
	Email    string `json:"email,omitempty"`
	Name     string `json:"name,omitempty"` // from the account table; empty for an address it does not know
	EE       string `json:"ee,omitempty"`   // where the photo is
	At       string `json:"at"`
}

// sharedMailDTO is a shared message in the list of the shares of an owner.
type sharedMailDTO struct {
	ID          int64      `json:"id"`
	Subject     string     `json:"subject"`
	SenderName  string     `json:"sender_name"`
	SenderEmail string     `json:"sender_email"`
	ReceivedAt  string     `json:"received_at"`
	Mailbox     string     `json:"mailbox,omitempty"` // the name of its mailbox, for somebody who owns more than one
	Shares      []shareDTO `json:"shares"`
}

// personFoundDTO is a person the dialog of a share offers.
type personFoundDTO struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	EE    string `json:"ee,omitempty"`
}

// shareRequest is the body of a request to share messages or to take shares back: the messages (ids of the page), the
// addresses of named people, and everybody who signs in. To take back, no people and not everybody means every share of
// the messages.
type shareRequest struct {
	IDs      []int64  `json:"ids"`
	To       []string `json:"to"`
	Everyone bool     `json:"everyone"`
}

// maxShareBody is the most a body of a share may hold: model.MaxShareMessages ids and model.MaxShareKeys addresses fit
// many times over.
const maxShareBody = 64 << 10

// keys are the keys of the shares of a request, in their stored form; named are the addresses alone. ok is false when an
// id or an address is not one, or when there are too many of either.
func (q shareRequest) keys() (keys, named []string, ok bool) {
	if len(q.IDs) == 0 || len(q.IDs) > model.MaxShareMessages || len(q.To) > model.MaxShareKeys {
		return nil, nil, false
	}
	for _, id := range q.IDs {
		if id < 1 {
			return nil, nil, false
		}
	}
	for _, a := range q.To {
		k, valid := model.ShareKey(a)
		if !valid || k == model.ShareEveryone {
			return nil, nil, false
		}
		if !slices.Contains(named, k) {
			named = append(named, k)
		}
	}
	keys = slices.Clone(named)
	if q.Everyone {
		keys = append(keys, model.ShareEveryone)
	}
	return keys, named, true
}

// readShareRequest reads the body of a request about shares. The body is read before any answer: a connection that is
// closed with a request body still unread can end in a reset on Windows, and the browser would see a network error
// instead of the answer.
func readShareRequest(w http.ResponseWriter, r *http.Request) (shareRequest, error) {
	var q shareRequest
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxShareBody)).Decode(&q)
	return q, err
}

// sharesAllowed answers for a request about shares that is not one the page serves: a page of one mailbox, or a person who
// owns no mailbox of the register. It returns false when it answered.
func (s *Server) sharesAllowed(w http.ResponseWriter, r *http.Request, who access.Principal) bool {
	if s.opt.Register == nil {
		apiError(w, r, http.StatusNotFound, "not_found", "err.register_off")
		return false
	}
	if !who.Admin {
		apiError(w, r, http.StatusForbidden, "forbidden", "err.owner_only")
		return false
	}
	return true
}

// shareFailed answers for an error of the register about shares.
func (s *Server) shareFailed(w http.ResponseWriter, r *http.Request, who access.Principal, what string, err error) {
	switch {
	case errors.Is(err, store.ErrOwnerOnly):
		apiError(w, r, http.StatusForbidden, "forbidden", "err.share_not_yours")
	case errors.Is(err, pg.ErrSharesUnavailable):
		apiError(w, r, http.StatusConflict, "shares_unavailable", "err.shares_unavailable")
	default:
		s.fail(w, r, who, what, err)
	}
}

// addShares shares messages of the person's mailboxes with named people (their accounts must be active) or with everybody
// who signs in.
func (s *Server) addShares(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.scriptRequest(w, r) {
		return
	}
	q, decodeErr := readShareRequest(w, r)
	if !s.sharesAllowed(w, r, who) {
		return
	}
	keys, named, ok := q.keys()
	if decodeErr != nil || !ok || len(keys) == 0 {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_share")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if !s.activePeople(ctx, w, r, who, named) {
		return
	}

	messages, added, err := s.opt.Register.Share(ctx, who.Scope(), q.IDs, keys, who.EE)
	if err != nil {
		s.shareFailed(w, r, who, "share", err)
		return
	}
	s.shareGen.Add(1)
	s.log.Info("mail was shared on the page", "ee", who.EE, "messages", messages, "people", len(named), "everyone", q.Everyone, "new_shares", added)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messages": messages, "added": added})
}

// removeShares takes shares of messages of the person's mailboxes back: the ones of the people and of everybody that the
// request names, or all of them.
func (s *Server) removeShares(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.scriptRequest(w, r) {
		return
	}
	q, decodeErr := readShareRequest(w, r)
	if !s.sharesAllowed(w, r, who) {
		return
	}
	keys, _, ok := q.keys()
	if decodeErr != nil || !ok {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_share")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	removed, err := s.opt.Register.Unshare(ctx, who.Scope(), q.IDs, keys)
	if err != nil {
		s.shareFailed(w, r, who, "unshare", err)
		return
	}
	s.shareGen.Add(1)
	s.log.Info("shares were taken back on the page", "ee", who.EE, "messages", len(q.IDs), "removed", removed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

// The lists of shared messages come in parts: at most maxSharedPart messages a part, and no part that starts past
// maxSharedOffset (the page of the shares is for managing them, not a second search).
const (
	maxSharedPart   = 100
	maxSharedOffset = 10000
)

// sharedQueryOf reads the part of a list of shared messages that a request asks for: key (an address, or * for everybody;
// only for the shares of the owner), q (a text of the subject or the sender), offset and limit. ok is false when the
// request is not one, which is answered.
func sharedQueryOf(w http.ResponseWriter, r *http.Request) (model.SharedQuery, bool) {
	v := r.URL.Query()
	q := model.SharedQuery{Text: strings.TrimSpace(v.Get("q")), Limit: 50}
	if utf8.RuneCountInString(q.Text) > maxFieldChars {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.filter_too_long")
		return q, false
	}
	if k := strings.TrimSpace(v.Get("key")); k != "" {
		key, ok := model.ShareKey(k)
		if !ok {
			apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_share")
			return q, false
		}
		q.Key = key
	}
	for _, x := range []struct {
		name     string
		to       *int
		min, max int
	}{{"offset", &q.Offset, 0, maxSharedOffset}, {"limit", &q.Limit, 1, maxSharedPart}} {
		s := v.Get(x.name)
		if s == "" {
			continue
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < x.min || n > x.max {
			apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_request")
			return q, false
		}
		*x.to = n
	}
	return q, true
}

// listShares lists the shared messages of the person's mailboxes, the most recently shared first: the part the request
// asks for (sharedQueryOf), and how many there are.
func (s *Server) listShares(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.sharesAllowed(w, r, who) {
		return
	}
	q, ok := sharedQueryOf(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	part, err := s.opt.Register.SharedMails(ctx, who.Scope(), q)
	if err != nil {
		s.fail(w, r, who, "shares", err)
		return
	}
	var all []model.Share
	for _, m := range part.Mails {
		all = append(all, m.Shares...)
	}
	people := s.sharePeople(ctx, who, all)
	var names map[int]string
	if owned := s.ownedMailboxes(ctx, who); len(owned) > 1 {
		names = map[int]string{}
		for _, b := range owned {
			names[b.Number] = b.Name
		}
	}
	out := make([]sharedMailDTO, 0, len(part.Mails))
	for _, m := range part.Mails {
		out = append(out, sharedMailDTO{
			ID: m.ID, Subject: m.Subject, SenderName: m.SenderName, SenderEmail: m.SenderEmail, ReceivedAt: rfc3339(m.ReceivedAt),
			Mailbox: names[m.Mailbox], Shares: shareDTOs(m.Shares, people),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"mails": out, "total": part.Total, "offset": q.Offset, "limit": q.Limit})
}

// peopleRequest is the body of a request about people rather than messages: the addresses of named people and everybody who
// signs in, or all of them (All: every person a whole mailbox is shared with).
type peopleRequest struct {
	To       []string `json:"to"`
	Everyone bool     `json:"everyone"`
	All      bool     `json:"all"`
}

// keys are the keys of the request in their stored form; named are the addresses alone. ok is false when an address is not
// one, or when there are too many.
func (q peopleRequest) keys() (keys, named []string, ok bool) {
	if len(q.To) > model.MaxShareKeys {
		return nil, nil, false
	}
	for _, a := range q.To {
		k, valid := model.ShareKey(a)
		if !valid || k == model.ShareEveryone {
			return nil, nil, false
		}
		if !slices.Contains(named, k) {
			named = append(named, k)
		}
	}
	keys = slices.Clone(named)
	if q.Everyone {
		keys = append(keys, model.ShareEveryone)
	}
	return keys, named, true
}

func readPeopleRequest(w http.ResponseWriter, r *http.Request) (peopleRequest, error) {
	var q peopleRequest
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxShareBody)).Decode(&q)
	return q, err
}

// removeAllShares takes back every single message of the person's mailboxes that is shared with the people (or everybody)
// of the request: all that is shared with them in one go. It needs at least one of them.
func (s *Server) removeAllShares(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.scriptRequest(w, r) {
		return
	}
	q, decodeErr := readPeopleRequest(w, r)
	if !s.sharesAllowed(w, r, who) {
		return
	}
	keys, named, ok := q.keys()
	if decodeErr != nil || !ok || len(keys) == 0 {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_share")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	removed, err := s.opt.Register.UnshareAll(ctx, who.Scope(), keys)
	if err != nil {
		s.shareFailed(w, r, who, "unshare all", err)
		return
	}
	s.shareGen.Add(1)
	s.log.Info("all shares of people were taken back on the page", "ee", who.EE, "people", len(named), "everyone", q.Everyone, "removed", removed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}

// activePeople checks that the named addresses are those of active accounts, which a share must go to. It answers and
// returns false when they are not, or when they cannot be checked.
func (s *Server) activePeople(ctx context.Context, w http.ResponseWriter, r *http.Request, who access.Principal, named []string) bool {
	if len(named) == 0 {
		return true
	}
	if s.opt.Accounts == nil {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.share_people_off")
		return false
	}
	found, err := s.opt.Accounts.PeopleByEmail(ctx, named)
	if err != nil {
		s.fail(w, r, who, "share: the accounts", err)
		return false
	}
	var unknown []string
	for _, a := range named {
		if p, ok := found[a]; !ok || !p.Activated {
			unknown = append(unknown, a)
		}
	}
	if len(unknown) > 0 { // the person typed them: they may read them back
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": i18n.T(r.Context(), "err.share_unknown", i18n.P{"list": strings.Join(unknown, ", ")}), "code": "unknown_people", "unknown": unknown,
		})
		return false
	}
	return true
}

// sharePeople looks up the people behind the addresses of shares, for their names. A failure is logged and leaves the
// addresses without names.
func (s *Server) sharePeople(ctx context.Context, who access.Principal, shares []model.Share) map[string]personFoundDTO {
	if s.opt.Accounts == nil {
		return nil
	}
	var emails []string
	for _, sh := range shares {
		if sh.Key != model.ShareEveryone && !slices.Contains(emails, sh.Key) {
			emails = append(emails, sh.Key)
		}
	}
	if len(emails) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := s.opt.Accounts.PeopleByEmail(ctx, emails)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("the people a message is shared with could not be looked up: their names are not shown", "ee", who.EE, "error", err)
		}
		return nil
	}
	out := make(map[string]personFoundDTO, len(found))
	for e, a := range found {
		out[e] = personFoundDTO{Name: strings.TrimSpace(a.Name), Email: e, EE: strings.TrimSpace(a.EE)}
	}
	return out
}

// shareDTOs turns shares into what the page shows: everybody first, then the people.
func shareDTOs(shares []model.Share, people map[string]personFoundDTO) []shareDTO {
	out := make([]shareDTO, 0, len(shares))
	for _, sh := range shares {
		d := shareDTO{At: rfc3339(sh.At)}
		if sh.Key == model.ShareEveryone {
			d.Everyone = true
		} else {
			p := people[sh.Key]
			d.Email, d.Name, d.EE = sh.Key, p.Name, p.EE
		}
		out = append(out, d)
	}
	slices.SortStableFunc(out, func(a, b shareDTO) int {
		if a.Everyone != b.Everyone {
			if a.Everyone {
				return -1
			}
			return 1
		}
		return 0
	})
	return out
}

// maxPeopleFound is how many people the dialog of a share offers for what was typed.
const maxPeopleFound = 10

// findPeople offers the owner of a mailbox the people whose name, address or employee code holds what they typed (two
// characters at least), from the active accounts with an address: the people a message can be shared with. The person
// themselves is not offered.
func (s *Server) findPeople(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.sharesAllowed(w, r, who) {
		return
	}
	text := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(text) > maxFieldChars {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.filter_too_long")
		return
	}
	out := []personFoundDTO{}
	if s.opt.Accounts == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	found, err := s.opt.Accounts.FindPeople(ctx, text, maxPeopleFound)
	if err != nil {
		s.fail(w, r, who, "find people", err)
		return
	}
	self, _ := model.ShareKey(who.Email)
	for _, a := range found {
		if e, ok := model.ShareKey(a.Email); ok && e != model.ShareEveryone && e != self {
			out = append(out, personFoundDTO{Name: strings.TrimSpace(a.Name), Email: e, EE: strings.TrimSpace(a.EE)})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// sharerNames are the names the page gives the owners of mailboxes of the register, by number, for "shared by": the name
// of the account of the owner, else the name of the mailbox.
func (s *Server) sharerNames(ctx context.Context, who access.Principal, numbers []int) map[int]string {
	out := map[int]string{}
	if len(numbers) == 0 || s.opt.Register == nil {
		return out
	}
	info := s.boxInfo(ctx)
	owners := map[int]string{}
	var emails []string
	for _, n := range numbers {
		b, ok := info[n]
		if !ok {
			continue
		}
		out[n] = b.name
		if e, ok := model.ShareKey(b.owner); ok && e != model.ShareEveryone {
			owners[n] = e
			emails = append(emails, e)
		}
	}
	if s.opt.Accounts == nil || len(emails) == 0 {
		return out
	}
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	found, err := s.opt.Accounts.PeopleByEmail(lctx, emails)
	if err != nil {
		if lctx.Err() == nil {
			s.log.Warn("the owners of mailboxes could not be looked up: the names of the mailboxes are shown", "ee", who.EE, "error", err)
		}
		return out
	}
	for n, e := range owners {
		if a, ok := found[e]; ok && strings.TrimSpace(a.Name) != "" {
			out[n] = strings.TrimSpace(a.Name)
		}
	}
	return out
}
