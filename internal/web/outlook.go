package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"maillens/internal/access"
	"maillens/internal/auth"
	"maillens/internal/i18n"
	"maillens/internal/source"
	"maillens/internal/store"
)

// ErrOutlookUnavailable is what Options.OpenMessage returns when it could not reach an Outlook that is running on this
// computer; the page then asks the person to start Outlook.
var ErrOutlookUnavailable = errors.New("outlook is not running on this computer")

// scriptRequest says whether a request that changes something comes from the script of this page: it carries the header that
// a browser does not add to a form of another site, and no other site is named as its origin. With a sign-in the guard has
// asked that already; without one (the page that serves the owner on the loopback interface) nothing else would, and a page
// of another site could make the browser of the owner send the request.
func (s *Server) scriptRequest(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("X-Requested-With") != auth.RequestedWith || !auth.SameOrigin(r) {
		apiError(w, r, http.StatusForbidden, "forbidden", "err.forbidden")
		return false
	}
	return true
}

// fromThisComputer says whether the browser that asks is on the computer that runs this program. Without a sign-in the page
// only answers requests for loopback names, which is the same thing.
func (s *Server) fromThisComputer(r *http.Request) bool {
	if s.auth == nil {
		return true
	}
	return s.auth.FromThisComputer(r)
}

// noteNotHere says in the log, once for every address, why the owner at that address is not offered "Open in Outlook". The
// log is where somebody who misses the button looks, and the usual reason is a proxy that does not pass the address of the
// browser (or one that is not in web.trusted_proxies), so that the address of the browser is not an address of this computer.
func (s *Server) noteNotHere(r *http.Request) {
	if s.auth == nil || s.notHereN.Load() >= 100 {
		return
	}
	ip := s.auth.ClientIP(r)
	if _, seen := s.notHere.LoadOrStore(ip, true); seen {
		return
	}
	s.notHereN.Add(1)
	s.log.Info("Open in Outlook is not offered: the browser is not on the computer that runs maillens", "client", ip,
		"hint", "behind a reverse proxy the address of the browser is the one in X-Forwarded-For when the proxy is in web.trusted_proxies; it has to be an address of this computer")
}

// openMessage opens a message in a window of the Outlook of this computer. It is the owner's Outlook, and the window appears on
// the screen of this computer, so it is for the owner, and for a page that is open on this computer: a window that opens
// where nobody is looking is of no use, and one that opens in front of somebody else shows them the mail. It changes nothing
// in the mail, but it is a request that does something outside the page, so it must come from the script of the page.
func (s *Server) openMessage(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.scriptRequest(w, r) {
		return
	}
	switch {
	case s.opt.OpenMessage == nil:
		apiError(w, r, http.StatusNotFound, "not_found", "err.outlook_off")
		return
	case !who.Owns(s.home()): // the Outlook of this computer holds the mailbox of this process, and it is its owner's
		apiError(w, r, http.StatusForbidden, "forbidden", "err.owner_only")
		return
	case !s.fromThisComputer(r):
		apiError(w, r, http.StatusForbidden, "forbidden", "err.outlook_not_here")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	m, err := s.reader.Message(ctx, id, who.Scope())
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, r, http.StatusNotFound, "not_found", "err.msg_not_found")
		return
	}
	if err != nil {
		s.fail(w, r, who, "open in outlook", err)
		return
	}
	if m.Mailbox != s.home() || !m.Own { // a message of another mailbox is not in this Outlook
		apiError(w, r, http.StatusForbidden, "forbidden", "err.owner_only")
		return
	}
	if m.EntryID == "" {
		apiError(w, r, http.StatusNotFound, "not_found", "err.outlook_gone")
		return
	}
	switch err := s.opt.OpenMessage(ctx, m.StoreKey, m.EntryID); {
	case err == nil:
		s.log.Info("message opened in Outlook", "ee", who.EE, "message_id", id)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	case errors.Is(err, source.ErrGone):
		apiError(w, r, http.StatusNotFound, "not_found", "err.outlook_gone")
	case errors.Is(err, source.ErrNoStore):
		apiError(w, r, http.StatusNotFound, "not_found", "err.outlook_nostore")
	case errors.Is(err, ErrOutlookUnavailable):
		apiError(w, r, http.StatusServiceUnavailable, "unavailable", "err.outlook_unavailable")
	case errors.Is(err, context.DeadlineExceeded):
		apiError(w, r, http.StatusGatewayTimeout, "timeout", "err.outlook_timeout")
	default:
		if r.Context().Err() != nil {
			return // the browser went away
		}
		s.log.Warn("a message could not be opened in Outlook", "ee", who.EE, "message_id", id, "error", err)
		// the owner is the only one who gets here, and what Outlook said is what they need to fix it
		detail := strings.Join(strings.Fields(err.Error()), " ")
		if len(detail) > 300 {
			detail = strings.ToValidUTF8(detail[:300], "") + "..."
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{
			"error": i18n.T(r.Context(), "err.outlook_failed", i18n.P{"error": detail}), "code": "failed",
		})
	}
}
