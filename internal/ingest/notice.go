package ingest

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"maillens/internal/hook"
	"maillens/internal/model"
	"maillens/internal/store/pg"
)

// The notice of unread mail of a client (0.3.3). The client runs the hook (internal/hook) with its own Outlook; the page is
// its store (store.Notices over POST notice/{op}, under a lease of the lock of the notice) and, for a client that asks it
// to, its mail server: the page then writes the notice itself from the index of the client's mailbox and sends it through
// smtp, so that what it sends is always mail of that mailbox, to the address the client names, at most
// hook.MaxNoticesPerHour an hour.

// The limits of what a client may ask: the numbers of the settings of the notice (config.UnreadNotify) and of one notice.
const (
	maxNoticeAfter = 720
	maxNoticeChars = 2000
	maxNoticeIDs   = 1000 // a record of a decision about the mails of one check (save)
)

func (s *Server) noticeOp(w http.ResponseWriter, r *http.Request, c caller) {
	op := r.PathValue("op")
	body, err := readBody(w, r, 256<<10)
	if err != nil {
		fail(w, r, CodeTooLarge, "the request is too large or cannot be read")
		return
	}
	if op == NoticeTest {
		s.noticeTest(w, r, c, body)
		return
	}
	db, ok := s.readyIndex(w, r, c, "notice "+op)
	if !ok {
		return
	}
	if op == NoticeLock {
		s.grant(w, r, c, leaseNotice, "notice lock", func(ctx context.Context) (func(), error) {
			return db.LockNotices(ctx, hook.UnreadNotifyName)
		})
		return
	}
	l, ok := s.leaseOf(r, c, leaseNotice)
	if !ok {
		fail(w, r, CodeLease, "the lease of the lock of the notice ended: take the lock again")
		return
	}
	ctx := r.Context()
	switch op {
	case NoticeRenew:
		writeJSON(w, r, http.StatusOK, LeaseAnswer{Lease: l.id, Seconds: int(LeaseTime / time.Second)})
	case NoticeUnlock:
		s.endLeases(func(x *lease) bool { return x.id == l.id })
		writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
	case NoticeDue:
		var q model.NoticeQuery
		if err := decode(body, &q); err != nil {
			s.failed(w, r, c, "notice due", err)
			return
		}
		// the hook is the one of the notice, whatever the client names; it reads at most one notice and the text it shows
		q.Hook, q.Limit, q.BodyChars = hook.UnreadNotifyName, min(max(q.Limit, 1), hook.MaxMailsPerNotice), min(max(q.BodyChars, 0), hook.ReadChars(maxNoticeChars))
		mails, err := db.UnreadDue(ctx, model.AllMail(), q)
		if err != nil {
			s.failed(w, r, c, "notice due", err)
			return
		}
		if mails == nil {
			mails = []model.NoticeMail{}
		}
		writeJSON(w, r, http.StatusOK, mails)
	case NoticeSave:
		var a NoticeSaveArgs
		if err := decode(body, &a); err != nil {
			s.failed(w, r, c, "notice save", err)
			return
		}
		if len(a.IDs) > maxNoticeIDs {
			fail(w, r, CodeBadRequest, fmt.Sprintf("at most %d mails at once", maxNoticeIDs))
			return
		}
		if err := db.SaveNotices(ctx, hook.UnreadNotifyName, a.Outcome, a.IDs); err != nil {
			if strings.HasPrefix(err.Error(), "unknown outcome") {
				fail(w, r, CodeBadRequest, err.Error())
				return
			}
			s.failed(w, r, c, "notice save", err)
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
	case NoticeCount:
		var a NoticeCountArgs
		if err := decode(body, &a); err != nil {
			s.failed(w, r, c, "notice count", err)
			return
		}
		n, err := db.NoticesSent(ctx, hook.UnreadNotifyName, a.Since)
		if err != nil {
			s.failed(w, r, c, "notice count", err)
			return
		}
		writeJSON(w, r, http.StatusOK, NoticeTally{Sent: n})
	case NoticeSend:
		s.noticeSend(w, r, c, db, body)
	default:
		fail(w, r, CodeBadRequest, fmt.Sprintf("no operation %q of the notice", op))
	}
}

// noticeSend writes the notice about the mails the client names, from the index, and sends it through the mail server of
// the page. A mail that is read in the index meanwhile, or that has a decision already, is left out; one that comes from an
// address of the notice itself (a notice that came back) is recorded as skipped.
func (s *Server) noticeSend(w http.ResponseWriter, r *http.Request, c caller, db *pg.DB, body []byte) {
	if s.cfg.Mail == nil {
		fail(w, r, CodeNoNotices, "this page sends no notices of clients (clients.notices and smtp)")
		return
	}
	var a NoticeSendArgs
	if err := decode(body, &a); err != nil {
		s.failed(w, r, c, "notice send", err)
		return
	}
	a.To = strings.TrimSpace(a.To)
	switch {
	case !model.ValidAddress(a.To):
		fail(w, r, CodeBadRequest, "the notice goes to one e-mail address")
		return
	case len(a.IDs) == 0 || len(a.IDs) > hook.MaxMailsPerNotice:
		fail(w, r, CodeBadRequest, fmt.Sprintf("a notice lists 1 to %d mails", hook.MaxMailsPerNotice))
		return
	case a.AfterMinutes < 1 || a.AfterMinutes > maxNoticeAfter:
		fail(w, r, CodeBadRequest, fmt.Sprintf("after_minutes must be between 1 and %d", maxNoticeAfter))
		return
	case a.BodyChars < 0 || a.BodyChars > maxNoticeChars:
		fail(w, r, CodeBadRequest, fmt.Sprintf("body_chars must be between 0 and %d", maxNoticeChars))
		return
	}
	ctx := r.Context()
	sent, err := db.NoticesSent(ctx, hook.UnreadNotifyName, s.cfg.Now().Add(-time.Hour))
	if err != nil {
		s.failed(w, r, c, "notice send", err)
		return
	}
	if sent >= hook.MaxNoticesPerHour {
		writeJSON(w, r, StatusOf(CodeTooMany), Error{Code: CodeTooMany, Trouble: true,
			Error: fmt.Sprintf("the notices of the last hour reached the limit (%d)", hook.MaxNoticesPerHour)})
		return
	}
	mails, err := db.DueByID(ctx, model.AllMail(), hook.UnreadNotifyName, a.IDs, hook.ReadChars(a.BodyChars))
	if err != nil {
		s.failed(w, r, c, "notice send", err)
		return
	}
	own := []string{strings.ToLower(a.To), strings.ToLower(strings.TrimSpace(s.cfg.MailFrom))}
	var keep []model.NoticeMail
	var skipped, ids []int64
	for _, m := range mails {
		if addr := strings.ToLower(strings.TrimSpace(m.SenderEmail)); addr != "" && (addr == own[0] || addr == own[1]) {
			skipped = append(skipped, m.ID)
			continue
		}
		keep = append(keep, m)
		ids = append(ids, m.ID)
	}
	if len(skipped) > 0 {
		if err := db.SaveNotices(ctx, hook.UnreadNotifyName, model.NoticeSkipped, skipped); err != nil {
			s.failed(w, r, c, "notice send", err)
			return
		}
	}
	if len(keep) == 0 {
		writeJSON(w, r, http.StatusOK, NoticeSent{Skipped: len(skipped)})
		return
	}
	subject, text := hook.Compose(keep, time.Duration(a.AfterMinutes)*time.Minute, a.BodyChars)
	if err := s.cfg.Mail.Send(ctx, a.To, subject, text); err != nil {
		s.mailFailed(w, r, c, "a notice of unread mail of a client was not sent", err)
		return
	}
	// The client records the notice as well; a record that fails here is left to it, the notice is sent.
	if err := db.SaveNotices(context.WithoutCancel(ctx), hook.UnreadNotifyName, model.NoticeSent, ids); err != nil {
		s.cfg.Log.Error("a notice of a client was sent but could not be recorded", "ee", c.p.EE, "schema", c.schema, "error", err)
	}
	s.cfg.Log.Info("a notice of unread mail of a client was sent", "ee", c.p.EE, "schema", c.schema, "mails", len(keep), "skipped", len(skipped))
	writeJSON(w, r, http.StatusOK, NoticeSent{Sent: len(keep), Skipped: len(skipped)})
}

// noticeTest sends a test mail to the address the client names, through the mail server of the page: a sample notice
// that holds no mail. A client may send MaxTestsPerHour of them an hour.
func (s *Server) noticeTest(w http.ResponseWriter, r *http.Request, c caller, body []byte) {
	if s.cfg.Mail == nil {
		fail(w, r, CodeNoNotices, "this page sends no notices of clients (clients.notices and smtp)")
		return
	}
	var a NoticeTestArgs
	if err := decode(body, &a); err != nil {
		s.failed(w, r, c, "notice test", err)
		return
	}
	if a.To = strings.TrimSpace(a.To); !model.ValidAddress(a.To) {
		fail(w, r, CodeBadRequest, "the test mail goes to one e-mail address")
		return
	}
	now := s.cfg.Now()
	s.mu.Lock()
	recent := s.tests[c.rec.ID][:0]
	for _, at := range s.tests[c.rec.ID] {
		if now.Sub(at) < time.Hour {
			recent = append(recent, at)
		}
	}
	full := len(recent) >= MaxTestsPerHour
	if !full {
		recent = append(recent, now)
	}
	s.tests[c.rec.ID] = recent
	s.mu.Unlock()
	if full {
		fail(w, r, CodeTooMany, fmt.Sprintf("at most %d test mails an hour", MaxTestsPerHour))
		return
	}
	subject, text := hook.SampleNotice(s.cfg.Version)
	if err := s.cfg.Mail.Send(r.Context(), a.To, subject, text); err != nil {
		s.mailFailed(w, r, c, "a test mail of a client was not sent", err)
		return
	}
	s.cfg.Log.Info("a test mail of the notice of a client was sent", "ee", c.p.EE)
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

// mailFailure is an error of the mailer: it says whether the server or the settings are to blame, and whether the login
// was refused for good.
type mailFailure interface {
	error
	ServerTrouble() bool
	LoginRefused() bool
}

// mailFailed answers for a mail the mail server of the page did not take, with what it means for the mails. The text of the
// error is the mailer's (a phase and a code, never an address); the log says it as well.
func (s *Server) mailFailed(w http.ResponseWriter, r *http.Request, c caller, what string, err error) {
	if r.Context().Err() != nil {
		return // the client went away
	}
	var mf mailFailure
	trouble, login := false, false
	if errors.As(err, &mf) {
		trouble, login = mf.ServerTrouble(), mf.LoginRefused()
	}
	s.cfg.Log.Warn(what, "ee", c.p.EE, "schema", c.schema, "error", err)
	writeJSON(w, r, StatusOf(CodeMail), Error{Code: CodeMail, Trouble: trouble, Login: login,
		Error: "the mail server of the page did not take the mail: " + err.Error()})
}
