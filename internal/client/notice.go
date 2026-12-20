package client

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"maillens/internal/hook"
	"maillens/internal/ingest"
	"maillens/internal/mailer"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

// The notice of unread mail of the client (0.3.3) is the hook of "maillens serve" (internal/hook), run here: the client asks
// the Outlook of this computer whether a mail is still unread, the page keeps the index and what was decided about each
// mail (noticeStore), and the notice is sent by this computer through a mail server of its settings, or by the page through
// its own (noticeStore as the hook's Relay).

// OpenWatcher connects to the running Outlook of this computer for one check of the notice; it never starts one.
type OpenWatcher func(log *slog.Logger) (source.Watcher, error)

// noticeStore is the store of the hook on the page (store.Notices over POST notice/{op}), under a lease of the lock of the
// notice, and the relay of a notice that the page sends.
type noticeStore struct {
	r *Remote

	mu    sync.Mutex
	lease string
}

var (
	_ store.Notices = (*noticeStore)(nil)
	_ hook.Relay    = (*noticeStore)(nil)
)

func (n *noticeStore) op(ctx context.Context, name string, args, out any) error {
	n.mu.Lock()
	lease := n.lease
	n.mu.Unlock()
	return n.r.noticeOp(ctx, name, args, out, lease)
}

func (n *noticeStore) UnreadDue(ctx context.Context, _ model.Scope, q model.NoticeQuery) ([]model.NoticeMail, error) {
	var out []model.NoticeMail
	err := n.op(ctx, ingest.NoticeDue, q, &out)
	return out, err
}

func (n *noticeStore) SaveNotices(ctx context.Context, _, outcome string, ids []int64) error {
	return n.op(ctx, ingest.NoticeSave, ingest.NoticeSaveArgs{Outcome: outcome, IDs: ids}, nil)
}

func (n *noticeStore) NoticesSent(ctx context.Context, _ string, since time.Time) (int, error) {
	var out ingest.NoticeTally
	err := n.op(ctx, ingest.NoticeCount, ingest.NoticeCountArgs{Since: since}, &out)
	return out.Sent, err
}

// LockNotices takes the lock of the notice of the index on the page, and keeps its lease while the check lasts.
func (n *noticeStore) LockNotices(ctx context.Context, _ string) (func(), error) {
	n.mu.Lock()
	n.lease = ""
	n.mu.Unlock()
	var a ingest.LeaseAnswer
	if err := n.op(ctx, ingest.NoticeLock, map[string]string{}, &a); err != nil {
		return nil, err
	}
	n.mu.Lock()
	n.lease = a.Lease
	n.mu.Unlock()
	return keepLease(a.Seconds, func(ctx context.Context) error {
		return n.op(ctx, ingest.NoticeRenew, map[string]string{}, nil)
	}, func(ctx context.Context) {
		_ = n.op(ctx, ingest.NoticeUnlock, map[string]string{}, nil)
		n.mu.Lock()
		n.lease = ""
		n.mu.Unlock()
	}), nil
}

// SendNotice has the page write the notice about the mails and send it (hook.Relay). The page says how many mails the notice
// listed: one that it left out (read in the index meanwhile, decided already) was not told about.
func (n *noticeStore) SendNotice(ctx context.Context, to string, ids []int64, after time.Duration, excerptChars int) (int, error) {
	var out ingest.NoticeSent
	err := n.op(ctx, ingest.NoticeSend, ingest.NoticeSendArgs{To: to, IDs: ids, AfterMinutes: int(after / time.Minute), BodyChars: excerptChars}, &out)
	return out.Sent, err
}

// NoticeStatus is what the notice does, for the window.
type NoticeStatus struct {
	On        bool      `json:"on"`
	Via       string    `json:"via,omitempty"`
	LastCheck time.Time `json:"last_check,omitzero"`
	LastSent  time.Time `json:"last_sent,omitzero"`
	Sent      int       `json:"sent"`              // mails told about since the program started
	Problem   string    `json:"problem,omitempty"` // what the last check could not do
	Waiting   bool      `json:"waiting,omitempty"` // Outlook could not be reached
	Braked    bool      `json:"braked,omitempty"`  // the notices of the last hour reached the limit
}

// newNotifier makes the hook of the notice from the settings; a.mu is held.
func (a *App) newNotifier(r *Remote) *hook.Notifier {
	n := a.set.Notice
	var hide []string
	for _, addr := range []string{n.To, a.set.Email, n.SMTP.From} {
		if addr = strings.ToLower(strings.TrimSpace(addr)); strings.Contains(addr, "@") {
			hide = append(hide, addr)
		}
	}
	ns := &noticeStore{r: r}
	watch := a.opt.Watch
	log := a.log.With("part", "notice")
	nt := &hook.Notifier{
		Set: hook.Settings{
			To: n.To, After: time.Duration(n.AfterMinutes) * time.Minute, MaxAge: time.Duration(n.MaxAgeMinutes) * time.Minute,
			ExcerptChars: n.BodyChars, Hide: hide,
		},
		Store:   ns,
		Open:    func(context.Context) (source.Watcher, error) { return watch(log) },
		Log:     log,
		Checked: a.noticeChecked,
	}
	if n.Via == NoticeByServer {
		nt.Relay = ns
	} else {
		nt.Mail = mailer.New(noticeMailer(n.SMTP, a.set.smtpPassword()))
	}
	a.notice = NoticeStatus{On: true, Via: n.Via}
	return nt
}

func noticeMailer(s NoticeSMTP, password string) mailer.Settings {
	return mailer.Settings{Host: s.Host, Port: s.Port, Security: s.Security, User: s.User, Password: password, From: s.From}
}

// noticeChecked keeps what a check of the notice did, for the window. Its texts stay in the window and are not logged
// (the hook logs its own, without addresses).
func (a *App) noticeChecked(res hook.Result, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	a.notice.LastCheck, a.notice.Waiting, a.notice.Braked, a.notice.Problem = now, res.Waiting, res.Braked, ""
	if err != nil {
		a.notice.Problem = shortText(err)
	}
	if res.Sent > 0 {
		a.notice.LastSent = now
		a.notice.Sent += res.Sent
	}
}

// TestNotice sends a test mail to the address of the choice, the way the notice would be sent: through the page, or
// through the mail server of the choice (with the password that is kept, when none is typed). Its outcome is shown next
// to its button, not as the error of the window.
func (a *App) TestNotice(n NoticeChoice) error {
	a.mu.Lock()
	r, serverNotices := a.remote, a.hello.Notices
	n.PasswordSet = a.set.keepsPassword(n)
	kept := a.set.smtpPassword()
	a.mu.Unlock()
	n.Enabled = true // a test checks the settings as if the notice were on
	if err := n.check(serverNotices); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	if n.Via == NoticeByServer {
		if r == nil {
			return coded("no_server", "give the address of the page first")
		}
		return r.noticeOp(ctx, ingest.NoticeTest, ingest.NoticeTestArgs{To: n.To}, nil, "")
	}
	password := n.Password
	if password == "" && n.PasswordSet {
		password = kept
	}
	subject, body := hook.SampleNotice(a.opt.Version)
	s := NoticeSMTP{Host: n.Host, Port: n.Port, Security: n.Security, User: n.User, From: n.From}
	if err := mailer.New(noticeMailer(s, password)).Send(ctx, n.To, subject, body); err != nil {
		return &CodedError{Code: "mail_failed", Err: err}
	}
	return nil
}
