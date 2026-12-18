package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"maillens/internal/access"
	"maillens/internal/model"
	"maillens/internal/store"
	"maillens/internal/store/pg"
)

// The owner of a mailbox of a register can share the whole of it with named people: they see all its mail, the mail that
// comes later as well, but not what only the owner sees, and they cannot share it on (docs/mailboxes.md). The page of the
// shares (/shares) lists what the person shares, the whole mailboxes and the single messages, where it can be taken back,
// and what others share with them. As for the single messages, everything that changes a share must come from the script
// of the page and from the owner; the log names employee codes and counts, never an address or a subject.

// readerDTO is a person a whole mailbox is shared with.
type readerDTO struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
	EE    string `json:"ee,omitempty"`
	At    string `json:"at"`
}

// ownedBoxDTO is a mailbox of the person on the page of the shares.
type ownedBoxDTO struct {
	Number  int         `json:"number"`
	Name    string      `json:"name"`
	Mode    string      `json:"mode"`
	Shares  bool        `json:"shares"` // its index can hold shares of single messages
	Readers []readerDTO `json:"readers"`
}

// shareCountDTO is how many single messages are shared with a person, or with everybody.
type shareCountDTO struct {
	Everyone bool   `json:"everyone,omitempty"`
	Email    string `json:"email,omitempty"`
	Name     string `json:"name,omitempty"`
	EE       string `json:"ee,omitempty"`
	Mails    int64  `json:"mails"`
}

// sharedBoxDTO is a mailbox another owner shared whole with the person.
type sharedBoxDTO struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	Owner  string `json:"owner"` // the name of its owner (or of the mailbox)
	At     string `json:"at"`
}

// withMeMailDTO is a message another owner shared with the person, or with everybody.
type withMeMailDTO struct {
	ID          int64  `json:"id"`
	Subject     string `json:"subject"`
	SenderName  string `json:"sender_name"`
	SenderEmail string `json:"sender_email"`
	ReceivedAt  string `json:"received_at"`
	SharedBy    string `json:"shared_by"`
	SharedAt    string `json:"shared_at"`
	Everyone    bool   `json:"everyone,omitempty"` // shared with everybody who signs in, not with the person by name
}

// sharesData is what the page of the shares needs to know about the person.
type sharesData struct {
	Owner  bool // owns a mailbox of the register: the part of what they share
	Shares bool // may share single messages (canShare)
}

// sharesPage shows the shares of the person. A page of one mailbox has none: it goes to the search page.
func (s *Server) sharesPage(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if s.opt.Register == nil {
		http.Redirect(w, r, s.base+"/", http.StatusSeeOther)
		return
	}
	s.shares.render(w, r, http.StatusOK, &who, sharesData{Owner: who.Admin, Shares: s.canShare(r.Context(), who)})
}

// readerDTOs names the people a whole mailbox is shared with from the account table, in the order they were added.
func (s *Server) readerDTOs(ctx context.Context, who access.Principal, readers []model.MailboxReader) []readerDTO {
	shares := make([]model.Share, 0, len(readers))
	for _, rd := range readers {
		shares = append(shares, model.Share{Key: rd.Key})
	}
	people := s.sharePeople(ctx, who, shares)
	out := make([]readerDTO, 0, len(readers))
	for _, rd := range readers {
		p := people[rd.Key]
		out = append(out, readerDTO{Email: rd.Key, Name: p.Name, EE: p.EE, At: rfc3339(rd.At)})
	}
	return out
}

// sharesOverview is the head of the page of the shares: for an owner, their mailboxes with their mode and the people each
// is shared with whole, and how many single messages are shared with whom; for everybody, the mailboxes others share whole
// with them and how many single messages others shared with them.
func (s *Server) sharesOverview(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if s.opt.Register == nil {
		apiError(w, r, http.StatusNotFound, "not_found", "err.register_off")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	boxes, err := s.opt.Register.Mailboxes(ctx)
	if err != nil {
		s.fail(w, r, who, "shares overview", err)
		return
	}
	scope := who.Scope()
	owned := []ownedBoxDTO{}
	shared := []sharedBoxDTO{}
	var from []int
	for _, b := range boxes {
		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = b.Schema
		}
		switch sc := scope.Mailboxes[b.Number]; {
		case who.Owns(b.Number):
			owned = append(owned, ownedBoxDTO{Number: b.Number, Name: name, Mode: b.Mode, Shares: b.Shares, Readers: s.readerDTOs(ctx, who, b.Readers)})
		case sc.Whole:
			at := ""
			for _, rd := range b.Readers {
				if accountKey(who.Email) == rd.Key {
					at = rfc3339(rd.At)
				}
			}
			shared = append(shared, sharedBoxDTO{Number: b.Number, Name: name, At: at})
			from = append(from, b.Number)
		}
	}
	owners := s.sharerNames(ctx, who, from)
	for i := range shared {
		shared[i].Owner = owners[shared[i].Number]
	}
	out := map[string]any{"owner": who.Admin, "mailboxes": owned, "shared_mailboxes": shared}
	if who.Admin {
		counts, mails, err := s.opt.Register.ShareCounts(ctx, scope)
		if err != nil {
			s.fail(w, r, who, "share counts", err)
			return
		}
		var keys []model.Share
		for _, c := range counts {
			keys = append(keys, model.Share{Key: c.Key})
		}
		people := s.sharePeople(ctx, who, keys)
		list := make([]shareCountDTO, 0, len(counts))
		for _, c := range counts {
			d := shareCountDTO{Mails: c.Mails}
			if c.Key == model.ShareEveryone {
				d.Everyone = true
			} else {
				p := people[c.Key]
				d.Email, d.Name, d.EE = c.Key, p.Name, p.EE
			}
			list = append(list, d)
		}
		out["people"], out["mails"] = list, mails
	}
	withMe, err := s.opt.Register.SharedWithMe(ctx, scope, model.SharedQuery{Limit: 1})
	if err != nil {
		s.fail(w, r, who, "shared with me", err)
		return
	}
	out["with_me"] = withMe.Total
	writeJSON(w, http.StatusOK, out)
}

// accountKey is the address of an account in the stored form of a share, or "" when it has none.
func accountKey(email string) string {
	if k, ok := model.ShareKey(email); ok && k != model.ShareEveryone {
		return k
	}
	return ""
}

// sharedWithMe lists the messages others shared with the person or with everybody, the most recently shared first: the part
// the request asks for (sharedQueryOf, without a key), and how many there are. Whom else a message is shared with is not
// said.
func (s *Server) sharedWithMe(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if s.opt.Register == nil {
		apiError(w, r, http.StatusNotFound, "not_found", "err.register_off")
		return
	}
	q, ok := sharedQueryOf(w, r)
	if !ok {
		return
	}
	q.Key = ""
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	part, err := s.opt.Register.SharedWithMe(ctx, who.Scope(), q)
	if err != nil {
		s.fail(w, r, who, "shared with me", err)
		return
	}
	var from []int
	for _, m := range part.Mails {
		if !slices.Contains(from, m.Mailbox) {
			from = append(from, m.Mailbox)
		}
	}
	sharers := s.sharerNames(ctx, who, from)
	out := make([]withMeMailDTO, 0, len(part.Mails))
	for _, m := range part.Mails {
		d := withMeMailDTO{
			ID: m.ID, Subject: m.Subject, SenderName: m.SenderName, SenderEmail: m.SenderEmail, ReceivedAt: rfc3339(m.ReceivedAt),
			SharedBy: sharers[m.Mailbox], Everyone: true,
		}
		var last time.Time
		for _, sh := range m.Shares {
			if sh.Key != model.ShareEveryone {
				d.Everyone = false
			}
			if sh.At.After(last) {
				last = sh.At
			}
		}
		d.SharedAt = rfc3339(last)
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, map[string]any{"mails": out, "total": part.Total, "offset": q.Offset, "limit": q.Limit})
}

// readersRequest reads a request about the people a mailbox of the register is shared with: the number of the mailbox,
// which the person must own, and the body. ok is false when it answered.
func (s *Server) readersRequest(w http.ResponseWriter, r *http.Request, who access.Principal) (number int, q peopleRequest, named []string, ok bool) {
	if !s.scriptRequest(w, r) {
		return 0, q, nil, false
	}
	q, decodeErr := readPeopleRequest(w, r)
	if s.opt.Register == nil {
		apiError(w, r, http.StatusNotFound, "not_found", "err.register_off")
		return 0, q, nil, false
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || number < 1 || number > model.MaxMailbox {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_mailbox")
		return 0, q, nil, false
	}
	if !who.Owns(number) {
		apiError(w, r, http.StatusForbidden, "forbidden", "err.owner_only")
		return 0, q, nil, false
	}
	_, named, valid := q.keys()
	if decodeErr != nil || !valid || q.Everyone {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_share")
		return 0, q, nil, false
	}
	return number, q, named, true
}

// addReaders shares a whole mailbox of the person with named people, whose accounts must be active; never with everybody,
// and not with the person themselves, who sees all of it anyway.
func (s *Server) addReaders(w http.ResponseWriter, r *http.Request, who access.Principal) {
	number, _, named, ok := s.readersRequest(w, r, who)
	if !ok {
		return
	}
	if len(named) == 0 {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_share")
		return
	}
	if self := accountKey(who.Email); self != "" && slices.Contains(named, self) {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.share_self")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if !s.activePeople(ctx, w, r, who, named) {
		return
	}
	added, err := s.opt.Register.ShareMailbox(ctx, who.Scope(), number, named, who.EE)
	switch {
	case errors.Is(err, store.ErrOwnerOnly):
		apiError(w, r, http.StatusForbidden, "forbidden", "err.owner_only")
		return
	case errors.Is(err, pg.ErrTooManyReaders):
		apiError(w, r, http.StatusBadRequest, "too_many", "err.too_many_readers")
		return
	case err != nil:
		s.fail(w, r, who, "share a mailbox", err)
		return
	}
	s.shareGen.Add(1)
	s.log.Info("a whole mailbox was shared on the page", "ee", who.EE, "number", number, "people", len(named), "new", added)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "added": added})
}

// removeReaders takes a whole mailbox of the person back from named people, or from everybody it is shared with (all).
func (s *Server) removeReaders(w http.ResponseWriter, r *http.Request, who access.Principal) {
	number, q, named, ok := s.readersRequest(w, r, who)
	if !ok {
		return
	}
	if len(named) == 0 && !q.All || len(named) > 0 && q.All {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_share")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	removed, err := s.opt.Register.UnshareMailbox(ctx, who.Scope(), number, named)
	switch {
	case errors.Is(err, store.ErrOwnerOnly):
		apiError(w, r, http.StatusForbidden, "forbidden", "err.owner_only")
		return
	case err != nil:
		s.fail(w, r, who, "take a mailbox back", err)
		return
	}
	s.shareGen.Add(1)
	s.log.Info("a whole mailbox was taken back on the page", "ee", who.EE, "number", number, "people", len(named), "all", q.All, "removed", removed)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
}
