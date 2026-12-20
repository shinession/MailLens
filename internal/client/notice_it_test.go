package client

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"maillens/internal/hook"
	"maillens/internal/ingest"
	"maillens/internal/mailer"
	"maillens/internal/mailer/mailertest"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/source/fake"
	"maillens/internal/store"
)

// newTestApp is a client without a page, for what needs none (the look of the window).
func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	a, err := NewApp(context.Background(), Options{
		Version: "0.3.3", Dirs: Dirs{Roaming: dir + `\roaming`, Local: dir + `\local`}, Platform: &fakePlatform{},
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// pageMail is the mail server of the page in the tests.
type pageMail struct {
	mu   sync.Mutex
	sent []sentNotice
	err  error // every send fails with it while it is set
}

type sentNotice struct{ to, subject, body string }

func (m *pageMail) Send(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, sentNotice{to, subject, body})
	return nil
}

func (m *pageMail) all() []sentNotice {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]sentNotice(nil), m.sent...)
}

const pageFrom = "maillens@example.com"

// withPageMail starts the page again with a mail server for the notices of its clients.
func (e *pageEnv) withPageMail() *pageMail {
	m := &pageMail{}
	e.cfg.Mail = m
	e.start()
	return m
}

// unreadItem is a mail of the Inbox that is still unread, received ago before now.
func unreadItem(entry, subject string, ago time.Duration, sender string) fake.Item {
	it := mailItem(entry, subject, 0, "jane@example.com")
	it.Meta.ReceivedAt = time.Now().Add(-ago).UTC().Truncate(time.Second)
	it.Meta.ModifiedAt = it.Meta.ReceivedAt
	it.Meta.Unread = true
	if sender != "" {
		it.Meta.SenderEmail = sender
	}
	return it
}

// idsOf are the numbers of the mails in the index of Jane, by entry id.
func (e *pageEnv) idsOf(t *testing.T) map[string]int64 {
	t.Helper()
	rows, err := e.conn.Query(context.Background(), `SELECT entry_id, id FROM `+janeSchema+`.message`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var entry string
		var id int64
		if err := rows.Scan(&entry, &id); err != nil {
			t.Fatal(err)
		}
		out[entry] = id
	}
	return out
}

func (e *pageEnv) outcome(t *testing.T, id int64) string {
	t.Helper()
	var o string
	err := e.conn.QueryRow(context.Background(), `SELECT outcome FROM `+janeSchema+`.hook_notice WHERE hook = 'unread_notify' AND message_id = $1`, id).Scan(&o)
	if err != nil {
		return ""
	}
	return o
}

func inboxQuery(now time.Time) model.NoticeQuery {
	return model.NoticeQuery{StoreKey: janeBox, FolderPath: `Jane Doe\Inbox`, ReceivedBefore: now.Add(-10 * time.Minute),
		ReceivedAfter: now.Add(-60 * time.Minute), Limit: 20}
}

func TestTheNoticeOfAClientKeepsItsDecisionsOnThePageUnderALeaseOfItsOwn(t *testing.T) {
	e := newPageEnv(t)
	mail := e.withPageMail()
	ctx := context.Background()
	r := e.client("JANE01")
	if h, err := r.Hello(ctx); err != nil || !h.Notices {
		t.Fatalf("hello: %+v %v", h, err)
	}
	ns := &noticeStore{r: r}
	if _, err := ns.LockNotices(ctx, hook.UnreadNotifyName); !errors.Is(err, ErrNoMailbox) {
		t.Errorf("a lock of the notice before the set up: %v", err)
	}
	if _, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane Doe", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone}); err != nil {
		t.Fatal(err)
	}
	src := fake.New(mailbox(unreadItem("u1", "Lunch", 30*time.Minute, ""), unreadItem("u2", "Budget", 20*time.Minute, ""),
		unreadItem("young", "Too young", 2*time.Minute, "")))
	syncWith(t, r, src, nil)
	ids := e.idsOf(t)

	// every operation needs the lease of the lock of the notice: the one of the sync does not open them, nor the other way
	release, err := r.Lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	syncLease := r.lease
	if err := r.noticeOp(ctx, ingest.NoticeDue, inboxQuery(time.Now()), &[]model.NoticeMail{}, syncLease); !errors.Is(err, ErrLease) {
		t.Errorf("the lease of the sync opened the notice: %v", err)
	}
	unlock, err := ns.LockNotices(ctx, hook.UnreadNotifyName)
	if err != nil {
		t.Fatalf("the lock of the notice while a sync holds its own: %v", err)
	}
	r.lease = ns.lease
	if _, err := r.Known(ctx, janeBox); !errors.Is(err, ErrLease) {
		t.Errorf("the lease of the notice opened the sync: %v", err)
	}
	r.lease = syncLease
	release()
	other := &noticeStore{r: e.client("JANE01")}
	if _, err := other.LockNotices(ctx, hook.UnreadNotifyName); !errors.Is(err, store.ErrLocked) {
		t.Errorf("a second lock of the notice: %v", err)
	}

	due, err := ns.UnreadDue(ctx, model.AllMail(), inboxQuery(time.Now()))
	if err != nil || len(due) != 2 || due[0].Subject != "Lunch" || due[1].Subject != "Budget" || due[0].Excerpt != "" {
		t.Fatalf("due: %+v %v", due, err)
	}
	q := inboxQuery(time.Now())
	q.BodyChars, q.Hook, q.Limit = 7, "another_hook", 500 // the page keeps the hook of the notice and the limit of one notice
	if due, err := ns.UnreadDue(ctx, model.AllMail(), q); err != nil || len(due) != 2 || due[0].Excerpt != "invente" {
		t.Errorf("due with text: %+v %v", due, err)
	}
	if err := ns.SaveNotices(ctx, hook.UnreadNotifyName, model.NoticeRead, []int64{ids["u1"]}); err != nil {
		t.Fatal(err)
	}
	var pe *PageError
	if e.outcome(t, ids["u1"]) != model.NoticeRead {
		t.Errorf("u1: %q", e.outcome(t, ids["u1"]))
	}
	// the page asks with the hook of the notice whatever the client names: the decision about u1 counts
	q = inboxQuery(time.Now())
	q.Hook = "another_hook"
	if due, err := ns.UnreadDue(ctx, model.AllMail(), q); err != nil || len(due) != 1 || due[0].Subject != "Budget" {
		t.Errorf("due under another hook: %+v %v", due, err)
	}
	if err := ns.SaveNotices(ctx, hook.UnreadNotifyName, model.NoticeRead, make([]int64, 1001)); !errors.As(err, &pe) || pe.Code != ingest.CodeBadRequest {
		t.Errorf("1001 mails at once: %v", err)
	}
	if err := ns.SaveNotices(ctx, hook.UnreadNotifyName, "lost", []int64{ids["u2"]}); !errors.As(err, &pe) || pe.Code != ingest.CodeBadRequest {
		t.Errorf("an outcome that is none: %v", err)
	}
	if n, err := ns.NoticesSent(ctx, hook.UnreadNotifyName, time.Now().Add(-time.Hour)); err != nil || n != 0 {
		t.Errorf("sent: %d %v", n, err)
	}

	// the page writes the notice from its index and sends it
	if told, err := ns.SendNotice(ctx, "jane.phone@example.com", []int64{ids["u1"], ids["u2"]}, 10*time.Minute, 300); err != nil || told != 1 {
		t.Fatalf("send: %d %v", told, err)
	}
	sent := mail.all()
	if len(sent) != 1 || sent[0].to != "jane.phone@example.com" || sent[0].subject != "MailLens: 1 unread · 1 封未读邮件" ||
		!strings.Contains(sent[0].body, "Subject 主题: Budget") || !strings.Contains(sent[0].body, "invented text of u2") ||
		strings.Contains(sent[0].body, "Lunch") {
		t.Fatalf("the notice (u1 was read meanwhile, so only u2): %+v", sent)
	}
	if e.outcome(t, ids["u2"]) != model.NoticeSent {
		t.Errorf("u2 is recorded as %q", e.outcome(t, ids["u2"]))
	}
	if n, _ := ns.NoticesSent(ctx, hook.UnreadNotifyName, time.Now().Add(-time.Hour)); n != 1 {
		t.Errorf("sent: %d", n)
	}
	// a mail that was told about is not told about again, whatever the client asks
	if told, err := ns.SendNotice(ctx, "jane.phone@example.com", []int64{ids["u2"]}, 10*time.Minute, 300); err != nil || told != 0 || len(mail.all()) != 1 {
		t.Errorf("again: %v, %d notices", err, len(mail.all()))
	}
	// a mail of another schema's numbers or that is not there tells nothing
	if _, err := ns.SendNotice(ctx, "jane.phone@example.com", []int64{999999}, 10*time.Minute, 300); err != nil || len(mail.all()) != 1 {
		t.Errorf("a number that is none: %v, %d notices", err, len(mail.all()))
	}
	for name, a := range map[string]ingest.NoticeSendArgs{
		"two addresses": {To: "a@example.com, b@example.com", IDs: []int64{ids["young"]}, AfterMinutes: 10},
		"no mail":       {To: "a@example.com", AfterMinutes: 10},
		"21 mails":      {To: "a@example.com", IDs: make([]int64, 21), AfterMinutes: 10},
		"no wait":       {To: "a@example.com", IDs: []int64{ids["young"]}},
		"long text":     {To: "a@example.com", IDs: []int64{ids["young"]}, AfterMinutes: 10, BodyChars: 2001},
	} {
		var pe *PageError
		if err := ns.op(ctx, ingest.NoticeSend, a, nil); !errors.As(err, &pe) || pe.Code != ingest.CodeBadRequest {
			t.Errorf("%s: %v", name, err)
		}
	}
	unlock()
	if ns.lease != "" {
		t.Error("the lease stayed after the unlock")
	}
	if _, err := ns.UnreadDue(ctx, model.AllMail(), inboxQuery(time.Now())); !errors.Is(err, ErrLease) {
		t.Errorf("after the unlock: %v", err)
	}
	if unlock2, err := other.LockNotices(ctx, hook.UnreadNotifyName); err != nil {
		t.Errorf("the lock after the unlock: %v", err)
	} else {
		unlock2()
	}
}

func TestThePageLeavesOutANoticeThatCameBackAndKeepsToItsLimits(t *testing.T) {
	e := newPageEnv(t)
	mail := e.withPageMail()
	ctx := context.Background()
	r := e.client("JANE01")
	if _, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane Doe", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone}); err != nil {
		t.Fatal(err)
	}
	items := []fake.Item{unreadItem("back", "MailLens: 1 unread · 1 封未读邮件", 20*time.Minute, "MailLens@Example.com"),
		unreadItem("fwd", "Fwd: MailLens: 2 unread · 2 封未读邮件", 20*time.Minute, "jane.phone@example.com"),
		unreadItem("report", "Daily report", 20*time.Minute, pageFrom)}
	for i := range hook.MaxNoticesPerHour + 1 {
		items = append(items, unreadItem(fmt.Sprintf("m%02d", i), fmt.Sprintf("Mail %d", i), 20*time.Minute, ""))
	}
	syncWith(t, r, fake.New(mailbox(items...)), nil)
	ids := e.idsOf(t)
	ns := &noticeStore{r: r}
	unlock, err := ns.LockNotices(ctx, hook.UnreadNotifyName)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	// one notice lists at most hook.MaxMailsPerNotice mails, whatever the client asks for
	big := inboxQuery(time.Now())
	big.Limit = 500
	if due, err := ns.UnreadDue(ctx, model.AllMail(), big); err != nil || len(due) != hook.MaxMailsPerNotice {
		t.Errorf("due with a limit of 500: %d %v", len(due), err)
	}

	// a notice that came back is recorded as skipped and not sent
	var out ingest.NoticeSent
	if err := ns.op(ctx, ingest.NoticeSend, ingest.NoticeSendArgs{To: "Jane.Phone@example.com", IDs: []int64{ids["back"], ids["fwd"]}, AfterMinutes: 10}, &out); err != nil ||
		out.Sent != 0 || out.Skipped != 2 || len(mail.all()) != 0 {
		t.Fatalf("%+v %v, %d notices", out, err, len(mail.all()))
	}
	if e.outcome(t, ids["back"]) != model.NoticeSkipped || e.outcome(t, ids["fwd"]) != model.NoticeSkipped {
		t.Errorf("%q %q", e.outcome(t, ids["back"]), e.outcome(t, ids["fwd"]))
	}
	// other mail from the address the page sends from is told about: programs of a company share one address (until 0.3.3 it was
	// left out, and nobody was told)
	if told, err := ns.SendNotice(ctx, "jane.phone@example.com", []int64{ids["report"]}, 10*time.Minute, 0); err != nil || told != 1 ||
		len(mail.all()) != 1 || !strings.Contains(mail.all()[0].body, "Daily report") || e.outcome(t, ids["report"]) != model.NoticeSent {
		t.Fatalf("%d %v, %d notices, %q", told, err, len(mail.all()), e.outcome(t, ids["report"]))
	}

	// a mail server that refuses the login: the client hears that the server is to blame and the login was refused
	mail.err = &mailer.Error{Phase: "auth", Code: 535, Enhanced: "5.7.8"}
	_, err = ns.SendNotice(ctx, "jane.phone@example.com", []int64{ids["m00"]}, 10*time.Minute, 0)
	var me *MailError
	if !errors.As(err, &me) || me.Code != ingest.CodeMail || !me.ServerTrouble() || !me.LoginRefused() || !strings.Contains(me.Error(), "535") {
		t.Fatalf("a refused login: %#v", err)
	}
	// one that refuses the text itself: the mail is to blame
	mail.err = &mailer.Error{Phase: "data", Code: 554}
	if _, err := ns.SendNotice(ctx, "jane.phone@example.com", []int64{ids["m00"]}, 10*time.Minute, 0); !errors.As(err, &me) || me.ServerTrouble() || me.LoginRefused() {
		t.Fatalf("a refused text: %#v", err)
	}
	if e.outcome(t, ids["m00"]) != "" {
		t.Errorf("a notice that was not sent is recorded: %q", e.outcome(t, ids["m00"]))
	}
	mail.err = nil

	// at most hook.MaxNoticesPerHour notices an hour (the one about the report is one of them)
	for i := range hook.MaxNoticesPerHour - 1 {
		if _, err := ns.SendNotice(ctx, "jane.phone@example.com", []int64{ids[fmt.Sprintf("m%02d", i)]}, 10*time.Minute, 0); err != nil {
			t.Fatalf("notice %d: %v", i, err)
		}
	}
	_, err = ns.SendNotice(ctx, "jane.phone@example.com", []int64{ids[fmt.Sprintf("m%02d", hook.MaxNoticesPerHour)]}, 10*time.Minute, 0)
	if !errors.As(err, &me) || me.Code != ingest.CodeTooMany || !me.ServerTrouble() || len(mail.all()) != hook.MaxNoticesPerHour {
		t.Fatalf("one more: %#v, %d notices", err, len(mail.all()))
	}

	// the test mail: through the page, without a lease, at most ingest.MaxTestsPerHour an hour
	for i := range ingest.MaxTestsPerHour {
		if err := r.noticeOp(ctx, ingest.NoticeTest, ingest.NoticeTestArgs{To: "jane.phone@example.com"}, nil, ""); err != nil {
			t.Fatalf("test %d: %v", i, err)
		}
	}
	last := mail.all()[len(mail.all())-1]
	if !strings.Contains(last.subject, "MailLens") || last.to != "jane.phone@example.com" {
		t.Errorf("the test mail: %+v", last)
	}
	if err := r.noticeOp(ctx, ingest.NoticeTest, ingest.NoticeTestArgs{To: "jane.phone@example.com"}, nil, ""); !errors.As(err, &me) || me.Code != ingest.CodeTooMany {
		t.Errorf("one test too many: %#v", err)
	}
	e.clock.jump(61 * time.Minute)
	if err := r.noticeOp(ctx, ingest.NoticeTest, ingest.NoticeTestArgs{To: "jane.phone@example.com"}, nil, ""); err != nil {
		t.Errorf("a test an hour later: %v", err)
	}
}

func TestAPageWithoutAMailServerSendsNoNotices(t *testing.T) {
	e := newPageEnv(t) // no Mail
	ctx := context.Background()
	r := e.client("JANE01")
	if h, err := r.Hello(ctx); err != nil || h.Notices {
		t.Fatalf("hello: %+v %v", h, err)
	}
	if _, err := r.SetupMailbox(ctx, ingest.MailboxRequest{Name: "Jane Doe", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone}); err != nil {
		t.Fatal(err)
	}
	syncWith(t, r, fake.New(mailbox(unreadItem("u1", "Lunch", 30*time.Minute, ""))), nil)
	ns := &noticeStore{r: r}
	unlock, err := ns.LockNotices(ctx, hook.UnreadNotifyName)
	if err != nil {
		t.Fatal(err) // the store of the notice works: the client may send the notices itself
	}
	defer unlock()
	var me *MailError
	if _, err := ns.SendNotice(ctx, "jane.phone@example.com", []int64{e.idsOf(t)["u1"]}, 10*time.Minute, 0); !errors.As(err, &me) || me.Code != ingest.CodeNoNotices || !me.ServerTrouble() {
		t.Errorf("send: %#v", err)
	}
	if err := r.noticeOp(ctx, ingest.NoticeTest, ingest.NoticeTestArgs{To: "jane.phone@example.com"}, nil, ""); !errors.As(err, &me) || me.Code != ingest.CodeNoNotices {
		t.Errorf("test: %#v", err)
	}
}

func TestTheClientTellsAboutUnreadMailThroughThePage(t *testing.T) {
	e := newPageEnv(t)
	mail := e.withPageMail()
	data := mailbox(unreadItem("u1", "Lunch", 30*time.Minute, ""), unreadItem("young", "Too young", time.Minute, ""))
	data.Inbox, data.Own = `Jane Doe\Inbox`, "jane@example.com"
	src := fake.New(data)
	plat := &fakePlatform{}
	app, _ := e.app(t, src, plat)
	app.opt.Watch = func(*slog.Logger) (source.Watcher, error) { return src, nil }
	app.Start()
	waitFor(t, app, "the hello", func(s State) bool { return s.Hello != nil && s.Hello.Notices })
	if err := app.SignIn("jane01", "pw"); err != nil {
		t.Fatal(err)
	}
	notice := NoticeChoice{Enabled: true, Via: NoticeByServer, To: "jane.phone@example.com", AfterMinutes: 10, MaxAgeMinutes: 60, BodyChars: 100}
	// the test mail goes through the page, and is not an error of the window when it fails
	if err := app.TestNotice(notice); err != nil {
		t.Fatalf("test: %v", err)
	}
	if n := len(mail.all()); n != 1 {
		t.Fatalf("%d test mails", n)
	}
	if err := app.TestNotice(NoticeChoice{Via: NoticeByServer, To: "nobody"}); errorCode(err) != "notice_to" || app.State().Error != "" {
		t.Errorf("a test to no address: %v, window error %q", err, app.State().Error)
	}

	// the notice starts after the first run of the sync, and tells about the mail that waited long enough
	if err := app.StartSync(Choices{MailboxName: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone, Notice: notice}); err != nil {
		t.Fatal(err)
	}
	s := waitFor(t, app, "the notice", func(s State) bool { return s.Notice != nil && s.Notice.Sent > 0 })
	if !s.Notice.On || s.Notice.Via != NoticeByServer || s.Notice.Problem != "" || s.Settings.Notice.To != "jane.phone@example.com" {
		t.Errorf("the notice in the state: %+v %+v", s.Notice, s.Settings.Notice)
	}
	sent := mail.all()
	if len(sent) != 2 || !strings.Contains(sent[1].body, "Lunch") || strings.Contains(sent[1].body, "Too young") || sent[1].to != "jane.phone@example.com" {
		t.Fatalf("notices: %+v", sent)
	}
	ids := e.idsOf(t)
	if e.outcome(t, ids["u1"]) != model.NoticeSent || e.outcome(t, ids["young"]) != "" {
		t.Errorf("%q %q", e.outcome(t, ids["u1"]), e.outcome(t, ids["young"]))
	}

	// the page takes the sign-in back: the sync ends by itself, and the notice with it
	if _, err := e.conn.Exec(context.Background(), `UPDATE maillens_registry.client SET revoked_at = now()`); err != nil {
		t.Fatal(err)
	}
	e.cfg.Clients.Allowed = []string{"JANE01"} // a new page: no token cache
	e.start()
	app.mu.Lock()
	app.remote.base = e.srv.URL + "/maillens"
	app.mu.Unlock()
	app.SyncNow()
	waitFor(t, app, "the notice ended with the sync", func(s State) bool { return s.Phase == "login" && s.Notice == nil })

	// signing out stops the notice with the sync
	app.SignOut()
	if s := app.State(); s.Notice != nil {
		t.Errorf("the notice after the sign-out: %+v", s.Notice)
	}
}

func TestTheClientTellsAboutUnreadMailThroughItsOwnMailServer(t *testing.T) {
	e := newPageEnv(t) // the page sends no notices: this computer does
	srv := mailertest.New(t, mailertest.Options{Auth: []string{"PLAIN"}, AuthAlways: true, User: "jane", Pass: "pw"})
	data := mailbox(unreadItem("u1", "Lunch", 30*time.Minute, ""))
	data.Inbox, data.Own = `Jane Doe\Inbox`, "jane@example.com"
	src := fake.New(data)
	app, _ := e.app(t, src, &fakePlatform{})
	app.opt.Watch = func(*slog.Logger) (source.Watcher, error) { return src, nil }
	app.Start()
	waitFor(t, app, "the hello", func(s State) bool { return s.Hello != nil && s.Hello.Clients })
	if err := app.SignIn("jane01", "pw"); err != nil {
		t.Fatal(err)
	}
	notice := NoticeChoice{Enabled: true, Via: NoticeByClient, To: "jane.phone@example.com", AfterMinutes: 10, MaxAgeMinutes: 60, BodyChars: 100,
		Host: srv.Host, Port: srv.Port, Security: "none", User: "jane", Password: "pw", From: "jane@example.com"}
	wrong := notice
	wrong.Password = "nope"
	if err := app.TestNotice(wrong); errorCode(err) != "mail_failed" || !strings.Contains(err.Error(), "auth") {
		t.Errorf("a wrong password: %v (%s)", err, errorCode(err))
	}
	if err := app.TestNotice(notice); err != nil {
		t.Fatalf("test: %v", err)
	}
	// the window cannot say that a password is kept when none is
	claimed := notice
	claimed.Password, claimed.PasswordSet = "", true
	if err := app.StartSync(Choices{MailboxName: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone, Notice: claimed}); errorCode(err) != "smtp_login" {
		t.Errorf("a password that is said to be kept: %v", err)
	}
	if err := app.StartSync(Choices{MailboxName: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone, Notice: notice}); err != nil {
		t.Fatal(err)
	}
	s := waitFor(t, app, "the notice", func(s State) bool { return s.Notice != nil && s.Notice.Sent > 0 })
	if s.Notice.Via != NoticeByClient || !s.Settings.Notice.PasswordSet || s.Settings.Notice.Password != "" {
		t.Errorf("the state: %+v %+v", s.Notice, s.Settings.Notice)
	}
	msgs := srv.Messages()
	if len(msgs) != 2 || msgs[1].AuthUser != "jane" || len(msgs[1].To) != 1 || msgs[1].To[0] != "jane.phone@example.com" || !strings.Contains(textOf(t, msgs[1].Data), "Subject 主题: Lunch") {
		t.Fatalf("the mail server took %+v", msgs)
	}
	if e.outcome(t, e.idsOf(t)["u1"]) != model.NoticeSent {
		t.Errorf("u1 is recorded as %q on the page", e.outcome(t, e.idsOf(t)["u1"]))
	}
	// the test with the kept password: the window sends none
	kept := notice
	kept.Password = ""
	if err := app.TestNotice(kept); err != nil || len(srv.Messages()) != 3 {
		t.Errorf("a test with the kept password: %v, %d mails", err, len(srv.Messages()))
	}
	// the kept password does not go to another server
	elsewhere := kept
	elsewhere.Host = "localhost"
	if err := app.TestNotice(elsewhere); errorCode(err) != "smtp_login" {
		t.Errorf("the kept password for another server: %v", err)
	}
	// a notice that is switched off does not run
	off := kept
	off.Enabled = false
	if err := app.StartSync(Choices{MailboxName: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone, Notice: off}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, app, "the sync without the notice", func(s State) bool { return s.Status != nil && s.Status.State == StateIdle })
	if s := app.State(); s.Notice != nil || s.Settings.Notice.Enabled || !s.Settings.Notice.PasswordSet {
		t.Errorf("off: %+v %+v", s.Notice, s.Settings.Notice)
	}
}

func TestTheNoticeKeepsItsAddressesOutOfTheLogs(t *testing.T) {
	a := newTestApp(t)
	a.set.Email = "Jane@Example.com"
	a.set.Notice = Notice{Enabled: true, Via: NoticeByClient, To: " Jane.Phone@example.com", AfterMinutes: 5, MaxAgeMinutes: 50, BodyChars: 9,
		SMTP: NoticeSMTP{Host: "mail.example.com", Port: 25, Security: "none", From: "Robot@example.com"}}
	nt := a.newNotifier(NewRemote("http://server/maillens", "PC", "0.3.3", "en"))
	want := []string{"jane.phone@example.com", "jane@example.com", "robot@example.com"}
	if strings.Join(nt.Set.Hide, " ") != strings.Join(want, " ") || nt.Set.To != " Jane.Phone@example.com" ||
		nt.Set.After != 5*time.Minute || nt.Set.MaxAge != 50*time.Minute || nt.Set.ExcerptChars != 9 || nt.Relay != nil || nt.Mail == nil {
		t.Errorf("%+v", nt.Set)
	}
	a.set.Notice.Via = NoticeByServer
	if nt := a.newNotifier(NewRemote("http://server/maillens", "PC", "0.3.3", "en")); nt.Relay == nil || nt.Mail != nil {
		t.Errorf("the page sends: relay %v, mail %v", nt.Relay, nt.Mail)
	}
}

// textOf is the text of a mail as the mailer sends it (base64 after the headers).
func textOf(t *testing.T, data string) string {
	t.Helper()
	_, body, ok := strings.Cut(data, "\r\n\r\n")
	if !ok {
		t.Fatalf("a mail without a body: %q", data)
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSpace(body), "\r\n", ""))
	if err != nil {
		t.Fatalf("the body: %v", err)
	}
	return string(b)
}
