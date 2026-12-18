package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"maillens/internal/access"
	"maillens/internal/model"
	"maillens/internal/store"
)

// files is the attachment folder of the mailbox with the number: on a page of a register the folder of that mailbox (as
// FilesOf gives it), else the one of this process. nil: its attachments cannot be handed out here.
func (s *Server) files(number int) AttachmentOpener {
	if s.opt.Register != nil {
		if s.opt.FilesOf == nil {
			return nil
		}
		return s.opt.FilesOf(number)
	}
	if number != 0 {
		return nil
	}
	return s.opt.Files
}

// home is the number of the mailbox of this process: the one whose Outlook is on this computer (0 on a page of one mailbox).
func (s *Server) home() int {
	if s.opt.Register == nil {
		return 0
	}
	return s.opt.Register.Home()
}

// asOwnerOf is the person as the owner of the mailbox of a message or not: what only the owner sees of a message (its Bcc
// list, its read state, why it could not be read, the button for Outlook) follows the mailbox the message is in. On a page
// of one mailbox it changes nothing (the message is the owner's exactly when the person is the owner).
func asOwnerOf(who access.Principal, m model.Message) access.Principal {
	who.Admin = m.Own
	return who
}

// boxEntry is what the page needs of a mailbox of the register: its name, the address of its owner, whether its index can
// hold shares, its mode, and the people the whole of it is shared with.
type boxEntry struct {
	name    string
	owner   string
	shares  bool
	mode    string
	readers []model.MailboxReader
}

// boxInfo describes the mailboxes of the register by number; nil on a page of one mailbox, or when the register cannot be
// read (which is logged).
func (s *Server) boxInfo(ctx context.Context) map[int]boxEntry {
	if s.opt.Register == nil {
		return nil
	}
	boxes, err := s.opt.Register.Mailboxes(ctx)
	if err != nil {
		s.log.Warn("the mailboxes of the register cannot be read", "error", err)
		return nil
	}
	out := make(map[int]boxEntry, len(boxes))
	for _, b := range boxes {
		name := strings.TrimSpace(b.Name)
		if name == "" {
			name = b.Schema
		}
		out[b.Number] = boxEntry{name: name, owner: b.OwnerEmail, shares: b.Shares, mode: b.Mode, readers: b.Readers}
	}
	return out
}

// mailboxLabels are the names of the mailboxes of the register by number, for the results that come from a mailbox that is
// not the person's own; nil when the page shows one mailbox, or the person can see mail of one mailbox only. What is shared
// with the person does not count: such a result says who shared it instead.
func (s *Server) mailboxLabels(ctx context.Context, who access.Principal) map[int]string {
	info := s.boxInfo(ctx)
	if info == nil {
		return nil
	}
	scope := who.Scope()
	labels := map[int]string{}
	seen := 0
	for n, b := range info {
		if sc, ok := scope.Mailboxes[n]; ok && (sc.SeesAll() || len(sc.Matchable()) > 0) {
			seen++
		}
		labels[n] = b.name
	}
	if seen < 2 {
		return nil
	}
	return labels
}

// canShare says whether the person may share mail on this page: it shows a register, and they own a mailbox of it whose index
// can hold shares.
func (s *Server) canShare(ctx context.Context, who access.Principal) bool {
	if s.opt.Register == nil || !who.Admin {
		return false
	}
	for n, b := range s.boxInfo(ctx) {
		if b.shares && who.Owns(n) {
			return true
		}
	}
	return false
}

// ownedMailboxes are the mailboxes of the register that the person owns.
func (s *Server) ownedMailboxes(ctx context.Context, who access.Principal) []mailboxDTO {
	boxes, err := s.opt.Register.Mailboxes(ctx)
	if err != nil {
		s.log.Warn("the mailboxes of the register cannot be read", "error", err)
		return nil
	}
	out := []mailboxDTO{}
	for _, b := range boxes {
		if who.Owns(b.Number) {
			name := strings.TrimSpace(b.Name)
			if name == "" {
				name = b.Schema
			}
			out = append(out, mailboxDTO{Number: b.Number, Name: name, Mode: b.Mode})
		}
	}
	return out
}

// setMailboxMode lets the owner of a mailbox of the register say who else may see its mail: "shared" (everybody who signs in
// sees the mail they are part of) or "private" (nobody). It changes what other people see, so it must come from the script
// of the page, and only the owner of that mailbox may do it.
func (s *Server) setMailboxMode(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.scriptRequest(w, r) {
		return
	}
	if s.opt.Register == nil {
		apiError(w, r, http.StatusNotFound, "not_found", "err.register_off")
		return
	}
	number, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || number < 1 || number > model.MaxMailbox {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_mailbox")
		return
	}
	// the body is read before any answer: a connection that is closed with a request body still unread can end in a reset
	// on Windows, and the browser would see a network error instead of the answer
	var body struct {
		Mode string `json:"mode"`
	}
	decodeErr := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body)
	if !who.Owns(number) {
		apiError(w, r, http.StatusForbidden, "forbidden", "err.owner_only")
		return
	}
	if decodeErr != nil || (body.Mode != model.MailboxShared && body.Mode != model.MailboxPrivate) {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_mode")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	switch err := s.opt.Register.SetMode(ctx, number, body.Mode, who.EE); {
	case errors.Is(err, store.ErrNotFound):
		apiError(w, r, http.StatusNotFound, "not_found", "err.bad_mailbox")
		return
	case err != nil:
		s.fail(w, r, who, "mailbox mode", err)
		return
	}
	s.log.Info("the mode of a mailbox was changed on the page", "ee", who.EE, "number", number, "mode", body.Mode)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "number": number, "mode": body.Mode})
}
