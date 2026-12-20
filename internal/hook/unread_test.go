package hook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"maillens/internal/mailer"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

const (
	inboxStore = "mailbox:me@example.com"
	inboxPath  = `Mailbox - Me\Inbox`
	noticeTo   = "other@example.com"
	noticeFrom = "maillens@example.com"
)

// ---- fakes: the database, Outlook and the mail server, with the behaviour that the hook depends on ----

type fakeMsg struct {
	m      model.NoticeMail
	body   string
	folder string
	unread bool
}

type fakeStore struct {
	t       *testing.T
	now     func() time.Time
	msgs    []*fakeMsg
	decided map[int64]string
	batches []time.Time

	locked  bool
	lockErr error
	dueErr  error
	// SaveNotices fails saveFails times (for the outcome saveOutcome, any when empty)
	saveFails   int
	saveOutcome string

	queries []model.NoticeQuery
	scopes  []model.Scope
	saves   []string
}

var _ store.Notices = (*fakeStore)(nil)

// UnreadDue does what the statement of internal/store/pg does (which has its own tests against a real PostgreSQL).
func (f *fakeStore) UnreadDue(_ context.Context, scope model.Scope, q model.NoticeQuery) ([]model.NoticeMail, error) {
	f.queries, f.scopes = append(f.queries, q), append(f.scopes, scope)
	if f.dueErr != nil {
		return nil, f.dueErr
	}
	if !scope.All {
		return nil, store.ErrOwnerOnly
	}
	var out []model.NoticeMail
	for _, r := range f.msgs {
		if !r.unread || r.m.StoreKey != q.StoreKey || r.folder != q.FolderPath {
			continue
		}
		if r.m.ReceivedAt.After(q.ReceivedBefore) || !r.m.ReceivedAt.After(q.ReceivedAfter) {
			continue
		}
		if _, done := f.decided[r.m.ID]; done {
			continue
		}
		m := r.m
		if rs := []rune(r.body); q.BodyChars < len(rs) {
			m.Excerpt = string(rs[:max(q.BodyChars, 0)])
		} else {
			m.Excerpt = r.body
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ReceivedAt.Equal(out[j].ReceivedAt) {
			return out[i].ReceivedAt.Before(out[j].ReceivedAt)
		}
		return out[i].ID < out[j].ID
	})
	if q.Limit < len(out) {
		out = out[:q.Limit]
	}
	return out, nil
}

func (f *fakeStore) SaveNotices(_ context.Context, hook, outcome string, ids []int64) error {
	if hook != UnreadNotifyName {
		f.t.Errorf("hook %q", hook)
	}
	if f.saveFails > 0 && (f.saveOutcome == "" || f.saveOutcome == outcome) {
		f.saveFails--
		return errors.New("the database is down")
	}
	f.saves = append(f.saves, fmt.Sprintf("%s:%v", outcome, ids))
	for _, id := range ids {
		if _, done := f.decided[id]; !done {
			f.decided[id] = outcome
		}
	}
	if outcome == model.NoticeSent && len(ids) > 0 {
		f.batches = append(f.batches, f.now())
	}
	return nil
}

func (f *fakeStore) NoticesSent(_ context.Context, _ string, since time.Time) (int, error) {
	n := 0
	for _, b := range f.batches {
		if b.After(since) {
			n++
		}
	}
	return n, nil
}

func (f *fakeStore) LockNotices(context.Context, string) (func(), error) {
	switch {
	case f.lockErr != nil:
		return nil, f.lockErr
	case f.locked:
		return nil, store.ErrLocked
	}
	return func() {}, nil
}

type fakeWatcher struct {
	inbox    source.Folder
	inboxErr error
	own      string
	unread   map[string]bool // by entry id; an entry that is not there is unread
	errs     map[string]error
	asked    []string
	closed   int
}

var _ source.Watcher = (*fakeWatcher)(nil)

func (w *fakeWatcher) Inbox(context.Context) (source.Folder, error) { return w.inbox, w.inboxErr }
func (w *fakeWatcher) OwnAddress(context.Context) string            { return w.own }
func (w *fakeWatcher) Close() error                                 { w.closed++; return nil }
func (w *fakeWatcher) Unread(_ context.Context, storeKey, entryID string) (bool, error) {
	w.asked = append(w.asked, entryID)
	if err := w.errs[entryID]; err != nil {
		return false, err
	}
	if v, ok := w.unread[entryID]; ok {
		return v, nil
	}
	return true, nil
}

type sentMail struct{ to, subject, body string }

type fakeMail struct {
	sent     []sentMail
	failures int // the next sends fail
	err      error
	calls    int // every try to send, whether the server took the mail or not
}

func (m *fakeMail) Send(_ context.Context, to, subject, body string) error {
	m.calls++
	if m.failures > 0 {
		m.failures--
		return m.err
	}
	m.sent = append(m.sent, sentMail{to, subject, body})
	return nil
}

// rig is a notice with a clock that only moves when the test says so.
type rig struct {
	t       *testing.T
	now     time.Time
	st      *fakeStore
	w       *fakeWatcher
	mail    *fakeMail
	n       *Notifier
	opens   atomic.Int32
	openErr error
	log     *bytes.Buffer
	nextID  int64
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{t: t, now: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC), nextID: 1, log: &bytes.Buffer{}}
	r.st = &fakeStore{t: t, now: func() time.Time { return r.now }, decided: map[int64]string{}}
	r.w = &fakeWatcher{inbox: source.Folder{StoreKey: inboxStore, Path: inboxPath, EntryID: "inbox"}, unread: map[string]bool{}, errs: map[string]error{}}
	r.mail = &fakeMail{err: &mailer.Error{Phase: "data", Code: 554, Enhanced: "5.7.1"}} // the server refuses the text itself
	r.n = &Notifier{
		Set:   Settings{To: noticeTo, After: 10 * time.Minute, MaxAge: 60 * time.Minute, ExcerptChars: 300, Hide: []string{noticeTo, noticeFrom}},
		Store: r.st, Mail: r.mail, Now: func() time.Time { return r.now },
		Log: slog.New(slog.NewTextHandler(r.log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Open: func(context.Context) (source.Watcher, error) {
			r.opens.Add(1)
			if r.openErr != nil {
				return nil, r.openErr
			}
			return r.w, nil
		},
	}
	return r
}

// add puts a message that is unread in the Inbox into the index, received ago before the clock.
func (r *rig) add(ago time.Duration, mods ...func(*fakeMsg)) *fakeMsg {
	id := r.nextID
	r.nextID++
	m := &fakeMsg{
		m: model.NoticeMail{
			ID: id, StoreKey: inboxStore, EntryID: fmt.Sprintf("entry-%d", id), ReceivedAt: r.now.Add(-ago),
			SenderName: "Zhang San", SenderEmail: "zhang@example.com", Subject: fmt.Sprintf("Subject %d", id),
		},
		body: "Body of the mail", folder: inboxPath, unread: true,
	}
	for _, f := range mods {
		f(m)
	}
	r.st.msgs = append(r.st.msgs, m)
	return m
}

func (r *rig) tick() (Result, error) {
	r.t.Helper()
	return r.n.Tick(context.Background())
}

func (r *rig) advance(d time.Duration) { r.now = r.now.Add(d) }

func (r *rig) logLines(substr, level string) int {
	n := 0
	for _, l := range strings.Split(r.log.String(), "\n") {
		if strings.Contains(l, substr) && strings.Contains(l, "level="+level) {
			n++
		}
	}
	return n
}

func from(addr string) func(*fakeMsg) { return func(m *fakeMsg) { m.m.SenderEmail = addr } }
func subject(s string) func(*fakeMsg) { return func(m *fakeMsg) { m.m.Subject = s } }

func min(d int) time.Duration { return time.Duration(d) * time.Minute }

// ---- what the notice does ----

func TestMailThatStaysUnreadIsToldAboutOnce(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	res, err := r.tick()
	if err != nil || res.Sent != 1 || res.Due != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(r.mail.sent) != 1 {
		t.Fatalf("%d notices", len(r.mail.sent))
	}
	n := r.mail.sent[0]
	if n.to != noticeTo || n.subject != "MailLens: 1 unread · 1 封未读邮件" {
		t.Errorf("%+v", n)
	}
	for _, want := range []string{"From 发件人: Zhang San <zhang@example.com>", "Subject 主题: " + m.m.Subject, "Text 正文: Body of the mail"} {
		if !strings.Contains(n.body, want) {
			t.Errorf("the notice does not hold %q:\n%s", want, n.body)
		}
	}
	if r.st.decided[m.m.ID] != model.NoticeSent {
		t.Errorf("decided %v", r.st.decided)
	}
	if r.w.closed != 1 {
		t.Errorf("Outlook was closed %d times", r.w.closed)
	}

	// the next checks: nothing is asked of Outlook (not even a connection) and nothing is sent again
	for range 3 {
		r.advance(time.Minute)
		if res, err := r.tick(); err != nil || res != (Result{}) {
			t.Errorf("%+v %v", res, err)
		}
	}
	if len(r.mail.sent) != 1 || r.opens.Load() != 1 {
		t.Errorf("%d notices, %d connections", len(r.mail.sent), r.opens.Load())
	}
}

func TestMailThatIsTooYoungWaitsAndIsToldAboutWhenItIsOldEnough(t *testing.T) {
	r := newRig(t)
	r.add(min(5))
	if res, err := r.tick(); err != nil || res.Sent != 0 || res.Due != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if r.opens.Load() != 1 {
		t.Errorf("the first check finds the Inbox: one connection, got %d", r.opens.Load())
	}
	r.advance(min(4)) // 9 minutes
	if res, _ := r.tick(); res.Due != 0 || len(r.mail.sent) != 0 {
		t.Errorf("9 minutes is not 10: %+v", res)
	}
	if r.opens.Load() != 1 {
		t.Errorf("nothing was due: Outlook is not asked, got %d connections", r.opens.Load())
	}
	r.advance(min(1)) // 10 minutes
	if res, err := r.tick(); err != nil || res.Sent != 1 {
		t.Errorf("10 minutes is enough: %+v %v", res, err)
	}
}

func TestTheWindowOfTimeHasItsEdgesWhereTheSettingsPutThem(t *testing.T) {
	r := newRig(t)
	for _, ago := range []time.Duration{599 * time.Second, 600 * time.Second, 3599 * time.Second, 3600 * time.Second} {
		r.add(ago)
	}
	res, err := r.tick()
	if err != nil || res.Sent != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	// ids 2 and 3: received 10 minutes ago (at the edge: told about) and a second short of 60 minutes ago
	if _, ok := r.st.decided[2]; !ok {
		t.Error("mail that has waited exactly the time is told about")
	}
	if _, ok := r.st.decided[3]; !ok {
		t.Error("mail a second younger than the longest age is told about")
	}
	if _, ok := r.st.decided[1]; ok {
		t.Error("mail that has waited a second less than the time is not")
	}
	if _, ok := r.st.decided[4]; ok {
		t.Error("mail that is exactly as old as the longest age is not told about: switching the notice on, or starting the computer after a weekend, does not send the backlog")
	}
}

func TestMailThatWasReadMeanwhileIsNotToldAboutAndNotAskedAboutAgain(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	r.w.unread[m.m.EntryID] = false // read at the desk; the index (the last sync) still says unread
	res, err := r.tick()
	if err != nil || res.Read != 1 || res.Sent != 0 || len(r.mail.sent) != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if r.st.decided[m.m.ID] != model.NoticeRead {
		t.Errorf("%v", r.st.decided)
	}
	asked := len(r.w.asked)
	r.advance(min(1))
	_, _ = r.tick()
	if len(r.w.asked) != asked {
		t.Error("a mail that is read is not asked about again")
	}
}

func TestMailThatWasMovedOrDeletedMeanwhileIsRecorded(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	r.w.errs[m.m.EntryID] = fmt.Errorf("%w: moved", source.ErrGone)
	res, err := r.tick()
	if err != nil || res.Gone != 1 || res.Sent != 0 || r.st.decided[m.m.ID] != model.NoticeGone || len(r.mail.sent) != 0 {
		t.Errorf("%+v %v %v", res, err, r.st.decided)
	}
}

func TestOnlyTheInboxOfTheMailboxIsAskedFor(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	other := r.add(min(15), func(m *fakeMsg) { m.folder = `Mailbox - Me\Inbox\Projects` })
	pst := r.add(min(15), func(m *fakeMsg) { m.m.StoreKey = `pst:d:\backup.pst`; m.folder = inboxPath })
	read := r.add(min(15), func(m *fakeMsg) { m.unread = false })
	res, err := r.tick()
	if err != nil || res.Sent != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	for _, m := range []*fakeMsg{other, pst, read} {
		if _, ok := r.st.decided[m.m.ID]; ok {
			t.Errorf("message %d was told about", m.m.ID)
		}
	}

	q := r.st.queries[len(r.st.queries)-1]
	if q.Hook != UnreadNotifyName || q.StoreKey != inboxStore || q.FolderPath != inboxPath || q.Limit != MaxMailsPerNotice || q.BodyChars != 300*excerptReadFactor {
		t.Errorf("%+v", q)
	}
	if !q.ReceivedBefore.Equal(r.now.Add(-min(10))) || !q.ReceivedAfter.Equal(r.now.Add(-min(60))) {
		t.Errorf("the window %v .. %v", q.ReceivedAfter, q.ReceivedBefore)
	}
	for _, s := range r.st.scopes {
		if !s.All {
			t.Errorf("the notice reads the mail of the owner, in the scope of all mail: %+v", s)
		}
	}
}

func TestWhileOutlookIsNotRunningNothingIsSentAndTheTroubleIsLoggedOnce(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	r.openErr = errors.New("cannot connect to Outlook (HRESULT 0x800401E3)")
	for range 3 {
		res, err := r.tick()
		if err != nil || !res.Waiting || res.Sent != 0 {
			t.Fatalf("%+v %v", res, err)
		}
		r.advance(time.Minute)
	}
	if len(r.mail.sent) != 0 || len(r.st.decided) != 0 {
		t.Error("nothing is sent, and nothing is decided, while Outlook cannot say what is read")
	}
	if n := r.logLines("waiting for Outlook", "WARN"); n != 1 {
		t.Errorf("a trouble that does not change is warned about once, got %d:\n%s", n, r.log)
	}

	r.openErr = nil // a person starts Outlook
	res, err := r.tick()
	if err != nil || res.Sent != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	r.add(min(15))
	r.openErr = errors.New("cannot connect to Outlook (HRESULT 0x800401E3)")
	_, _ = r.tick()
	if n := r.logLines("waiting for Outlook", "WARN"); n != 2 {
		t.Errorf("a new trouble is warned about again, got %d", n)
	}
}

func TestWithoutTheInboxNothingIsAsked(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	r.w.inboxErr = fmt.Errorf("%w: no primary mailbox", source.ErrNoStore)
	res, err := r.tick()
	if err != nil || !res.Waiting || len(r.w.asked) != 0 || len(r.mail.sent) != 0 || len(r.st.queries) != 0 {
		t.Errorf("%+v %v asked %v queries %d", res, err, r.w.asked, len(r.st.queries))
	}
	if r.logLines("cannot find the Inbox", "WARN") != 1 {
		t.Errorf("%s", r.log)
	}
}

// "Whatever is unread is told about" (docs/adr/0002). Until 0.3.3 the mail of the addresses of the notice and of the account was
// left out, and where programs of the company send through the same address as the notice, none of their mail was told about.
func TestUnreadMailIsToldAboutWhoeverSentIt(t *testing.T) {
	r := newRig(t)
	r.w.own = "me@example.com"
	senders := []string{noticeTo, noticeFrom, "me@example.com", "  Me@Example.COM ", "", "zhang@example.com"}
	for _, addr := range senders {
		r.add(min(15), from(addr))
	}
	res, err := r.tick()
	if err != nil || res.Skipped != 0 || res.Sent != len(senders) || len(r.mail.sent) != 1 {
		t.Fatalf("%+v %v, %d notices", res, err, len(r.mail.sent))
	}
	for id, outcome := range r.st.decided {
		if outcome != model.NoticeSent {
			t.Errorf("message %d: %s", id, outcome)
		}
	}
}

// The one exception: a notice that comes back (forwarded, answered, or as the report that it could not be delivered) would
// make a notice about itself, for ever.
func TestANoticeThatComesBackIsNotToldAbout(t *testing.T) {
	r := newRig(t)
	one, _ := Compose([]model.NoticeMail{{Subject: "x"}}, 10*time.Minute, 0)
	twenty, _ := Compose(make([]model.NoticeMail, 20), 10*time.Minute, 0)
	back := []string{one, twenty, "FW: " + one, "Undeliverable: " + twenty, "自动答复: " + one + " "}
	for _, s := range back {
		r.add(min(15), subject(s), from("somebody@example.com"))
	}
	others := []string{"MailLens: test · 测试邮件", "MailLens: 3 unread", "About MailLens: 1 unread mail", "", "1 unread · 1 封未读邮件"}
	for _, s := range others {
		r.add(min(15), subject(s))
	}
	res, err := r.tick()
	if err != nil || res.Skipped != len(back) || res.Sent != len(others) {
		t.Fatalf("%+v %v", res, err)
	}
	for id, outcome := range r.st.decided {
		want := model.NoticeSent
		if id <= int64(len(back)) {
			want = model.NoticeSkipped
		}
		if outcome != want {
			t.Errorf("message %d: %s, want %s", id, outcome, want)
		}
	}
	if len(r.w.asked) != len(others) {
		t.Errorf("Outlook was asked about %v: a notice that came back is not even asked about", r.w.asked)
	}
}

func TestOneNoticeListsTwentyMailsAndTheOthersFollowInTheNext(t *testing.T) {
	r := newRig(t)
	for i := 1; i <= 25; i++ {
		r.add(min(14 + i)) // id 25 is the oldest
	}
	res, err := r.tick()
	if err != nil || res.Sent != MaxMailsPerNotice {
		t.Fatalf("%+v %v", res, err)
	}
	first := r.mail.sent[0].body
	if !strings.Contains(first, "Subject 主题: Subject 25\n") || strings.Contains(first, "Subject 主题: Subject 5\n") {
		t.Errorf("the oldest mail comes first and the 21st does not come yet:\n%s", first)
	}
	r.advance(time.Minute)
	res, err = r.tick()
	if err != nil || res.Sent != 5 || len(r.mail.sent) != 2 || len(r.st.decided) != 25 {
		t.Errorf("%+v %v, %d notices, %d decided", res, err, len(r.mail.sent), len(r.st.decided))
	}
	if r.mail.sent[1].subject != "MailLens: 5 unread · 5 封未读邮件" {
		t.Errorf("%q", r.mail.sent[1].subject)
	}
}

func TestANoticeThatTheServerRefusesIsTriedAgainAndGivenUpAfterThreeTries(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	r.mail.failures = 100
	for i := 1; i <= 3; i++ {
		res, err := r.tick()
		if err == nil || !strings.Contains(err.Error(), "was not sent") {
			t.Fatalf("try %d: %v", i, err)
		}
		if i < 3 && (res.Retry != 1 || res.Failed != 0 || len(r.st.decided) != 0) {
			t.Fatalf("try %d: %+v %v", i, res, r.st.decided)
		}
		if i == 3 && (res.Failed != 1 || r.st.decided[m.m.ID] != model.NoticeFailed) {
			t.Fatalf("try %d: %+v %v", i, res, r.st.decided)
		}
		r.advance(time.Minute)
	}
	if r.logLines("were given up", "ERROR") != 1 {
		t.Errorf("%s", r.log)
	}
	r.mail.failures = 0
	for range 3 {
		if res, err := r.tick(); err != nil || res != (Result{}) {
			t.Errorf("a mail that was given up is not tried again: %+v %v", res, err)
		}
	}
	if len(r.mail.sent) != 0 {
		t.Error("nothing was sent")
	}
}

func TestANoticeThatIsAcceptedAfterAFailureIsRecordedAsSent(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	r.mail.failures = 2
	for range 2 {
		if _, err := r.tick(); err == nil {
			t.Fatal("the send failed")
		}
	}
	res, err := r.tick()
	if err != nil || res.Sent != 1 || r.st.decided[m.m.ID] != model.NoticeSent {
		t.Fatalf("%+v %v %v", res, err, r.st.decided)
	}
	if len(r.n.tries) != 0 {
		t.Errorf("the tries of a mail that was told about are forgotten: %v", r.n.tries)
	}
}

// ---- a server that cannot be used is no fault of a mail ----

// The server or the settings are wrong, not the mails: no try is used, so the mails are not given up, and they are told about
// when the server takes a notice again.
func TestAServerThatCannotBeUsedUsesUpNoTriesAndTheMailIsToldAboutWhenItIsBack(t *testing.T) {
	for name, trouble := range map[string]error{
		"nothing listens":              &mailer.Error{Phase: "connect", Hint: "the connection was refused (check smtp.host and smtp.port)"},
		"the server does not answer":   &mailer.Error{Phase: "connect", Hint: "timed out"},
		"the connection is not secure": &mailer.Error{Phase: "tls", Hint: "the server does not offer STARTTLS (check smtp.security)"},
		"the greeting is refused":      &mailer.Error{Phase: "hello", Code: 554},
		"no login is offered":          &mailer.Error{Phase: "auth", Hint: "the server does not offer a login (check smtp.user)"},
		"the login fails for now":      &mailer.Error{Phase: "auth", Code: 454},
		"the sender is refused":        &mailer.Error{Phase: "from", Code: 550},
		"the recipient is refused":     &mailer.Error{Phase: "to", Code: 550},
		"the data is refused for now":  &mailer.Error{Phase: "data", Code: 451},
		"the connection broke":         &mailer.Error{Phase: "data", Hint: "timed out"},
		"the send was cancelled":       &mailer.Error{Phase: "data", Hint: "cancelled", Cause: context.Canceled},
		"an error that wraps one":      fmt.Errorf("while sending: %w", &mailer.Error{Phase: "connect", Hint: "timed out"}),
	} {
		r := newRig(t)
		m := r.add(min(15))
		r.mail.err, r.mail.failures = trouble, 1000
		for i := 1; i <= 10; i++ {
			res, err := r.tick()
			if err == nil || !strings.Contains(err.Error(), "was not sent") {
				t.Fatalf("%s, check %d: %v", name, i, err)
			}
			if res.Retry != 1 || res.Failed != 0 || res.Sent != 0 || len(r.st.decided) != 0 || len(r.n.tries) != 0 {
				t.Fatalf("%s, check %d: nothing is given up and no try is used: %+v decided %v tries %v", name, i, res, r.st.decided, r.n.tries)
			}
			r.advance(time.Minute)
		}
		if r.mail.calls != 10 {
			t.Errorf("%s: the server is asked at every check (a login that fails for good has its own rule): %d", name, r.mail.calls)
		}
		if r.logLines("were given up", "ERROR") != 0 {
			t.Errorf("%s: %s", name, r.log)
		}
		r.mail.failures = 0 // the server takes mail again
		res, err := r.tick()
		if err != nil || res.Sent != 1 || r.st.decided[m.m.ID] != model.NoticeSent || len(r.n.tries) != 0 {
			t.Errorf("%s: %+v %v %v", name, res, err, r.st.decided)
		}
	}
}

// Nothing is promised beyond the window: a mail that is older than the longest age is never told about, however it came to
// wait.
func TestAMailThatTheServerCouldNotTakeIsStillLeftOutWhenItIsTooOld(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	r.mail.err, r.mail.failures = &mailer.Error{Phase: "connect", Hint: "timed out"}, 1000
	for range 45 { // from 15 to 60 minutes old
		if _, err := r.tick(); err == nil {
			t.Fatal("the server is down")
		}
		r.advance(time.Minute)
	}
	r.advance(time.Minute) // 61 minutes: too old
	calls := r.mail.calls
	r.mail.failures = 0
	res, err := r.tick()
	if err != nil || res != (Result{}) || len(r.mail.sent) != 0 || r.mail.calls != calls || len(r.st.decided) != 0 {
		t.Errorf("%+v %v sent %d decided %v", res, err, len(r.mail.sent), r.st.decided)
	}
}

// A refusal of the text itself, or of something nobody foresaw, still ends: a failure that repeats for ever must not.
func TestAFailureThatIsNotKnownToBeTheServersCountsAsTheMailsOwn(t *testing.T) {
	for name, err := range map[string]error{
		"the server refuses the text for good": &mailer.Error{Phase: "data", Code: 554},
		"an answer at the very edge":           &mailer.Error{Phase: "data", Code: 500},
		"an error of another kind":             errors.New("something that nobody foresaw"),
		"a phase that is not known":            &mailer.Error{Phase: "somewhere", Code: 550},
		"an error that wraps the mailer's":     fmt.Errorf("while sending: %w", &mailer.Error{Phase: "data", Code: 554}),
	} {
		r := newRig(t)
		m := r.add(min(15))
		r.mail.err, r.mail.failures = err, 100
		for i := 1; i <= 3; i++ {
			res, tickErr := r.tick()
			if tickErr == nil || (i < 3 && res.Retry != 1) || (i == 3 && (res.Failed != 1 || r.st.decided[m.m.ID] != model.NoticeFailed)) {
				t.Fatalf("%s, try %d: %+v %v %v", name, i, res, tickErr, r.st.decided)
			}
			r.advance(time.Minute)
		}
	}
}

// The tries that the server's refusals of the text used stay: a failure of the server in between does not give them back, and
// does not add to them.
func TestTheTriesOfAMailSurviveAFailureOfTheServerInBetween(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	refuse := &mailer.Error{Phase: "data", Code: 554}
	down := &mailer.Error{Phase: "connect", Hint: "timed out"}
	for _, e := range []*mailer.Error{refuse, down, down, down, refuse} {
		r.mail.err, r.mail.failures = e, 1
		if res, err := r.tick(); err == nil || res.Failed != 0 {
			t.Fatalf("%+v %v", res, err)
		}
		r.advance(time.Minute)
	}
	if r.n.tries[m.m.ID] != 2 {
		t.Fatalf("two refusals of the text were tried, the server being down is no try: %v", r.n.tries)
	}
	r.mail.err, r.mail.failures = refuse, 1
	if res, err := r.tick(); err == nil || res.Failed != 1 || r.st.decided[m.m.ID] != model.NoticeFailed {
		t.Errorf("the third refusal of the text gives it up: %+v %v %v", res, err, r.st.decided)
	}
}

// ---- the login that is refused for good ----

// The same user and password can only be refused again, and a try every minute could lock the account: the server is left alone
// for half an hour, and nothing is given up meanwhile.
func TestAServerThatRefusedTheLoginForGoodIsLeftAloneForHalfAnHour(t *testing.T) {
	r := newRig(t)
	r.n.Set.MaxAge = 3 * time.Hour // the whole story takes an hour: the mail must still be young enough at the end
	m := r.add(min(15))
	r.mail.err, r.mail.failures = &mailer.Error{Phase: "auth", Code: 535, Enhanced: "5.7.8"}, 1000
	res, err := r.tick()
	if err == nil || !strings.Contains(err.Error(), "the login is not tried again for 30 minutes") || !strings.Contains(err.Error(), "535") || res.Retry != 1 || res.Failed != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if r.mail.calls != 1 || len(r.n.tries) != 0 || len(r.st.decided) != 0 {
		t.Fatalf("calls %d tries %v decided %v", r.mail.calls, r.n.tries, r.st.decided)
	}
	for i := 1; i <= 29; i++ { // the time of the refusal plus 1 to 29 minutes
		r.advance(time.Minute)
		res, err := r.tick()
		if err != nil || res.Retry != 1 || res.Failed != 0 || r.mail.calls != 1 {
			t.Fatalf("minute %d: %+v %v, the server was asked %d times", i, res, err, r.mail.calls)
		}
	}
	r.advance(59 * time.Second) // 29 minutes and 59 seconds
	if _, err := r.tick(); err != nil || r.mail.calls != 1 {
		t.Fatalf("one second short of the half hour: %v, asked %d times", err, r.mail.calls)
	}
	r.advance(time.Second) // exactly half an hour
	res, err = r.tick()
	if err == nil || r.mail.calls != 2 || res.Retry != 1 || res.Failed != 0 {
		t.Fatalf("the half hour is up and the server is asked again: %+v %v asked %d times", res, err, r.mail.calls)
	}
	// it refuses again: another half hour, and still nothing is given up
	r.advance(29 * time.Minute)
	if _, err := r.tick(); err != nil || r.mail.calls != 2 {
		t.Fatalf("%v, asked %d times", err, r.mail.calls)
	}
	r.advance(time.Minute)
	r.mail.failures = 0 // the account was put right on the server
	res, err = r.tick()
	if err != nil || res.Sent != 1 || r.st.decided[m.m.ID] != model.NoticeSent {
		t.Errorf("%+v %v %v", res, err, r.st.decided)
	}
}

// Only the login that was refused for good is left alone: any other trouble of the server is tried again at every check.
func TestOnlyALoginThatWasRefusedForGoodHoldsTheServerBack(t *testing.T) {
	for _, e := range []*mailer.Error{
		{Phase: "auth", Code: 454}, {Phase: "auth", Hint: "the server does not offer a login (check smtp.user)"},
		{Phase: "connect", Hint: "timed out"}, {Phase: "to", Code: 550}, {Phase: "data", Code: 554},
	} {
		r := newRig(t)
		r.add(min(15))
		r.mail.err, r.mail.failures = e, 1000
		for range 2 {
			_, _ = r.tick()
			r.advance(time.Minute)
		}
		if r.mail.calls != 2 || strings.Contains(r.log.String(), "not tried again") {
			t.Errorf("%+v: the server is asked at every check, asked %d times", e, r.mail.calls)
		}
	}
}

// The time of waiting is for sending only: what Outlook says about a mail is still looked at, so a mail that is read meanwhile is
// still recorded as read and is never told about.
func TestWhileTheServerIsLeftAloneWhatOutlookSaysIsStillLookedAt(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	r.mail.err, r.mail.failures = &mailer.Error{Phase: "auth", Code: 535}, 1
	if _, err := r.tick(); err == nil {
		t.Fatal("the login is refused")
	}
	r.advance(5 * time.Minute)
	r.w.unread[m.m.EntryID] = false // a person reads it
	res, err := r.tick()
	if err != nil || res.Read != 1 || r.st.decided[m.m.ID] != model.NoticeRead {
		t.Fatalf("%+v %v %v", res, err, r.st.decided)
	}
	r.advance(time.Hour)
	if res, err := r.tick(); err != nil || res != (Result{}) || len(r.mail.sent) != 0 {
		t.Errorf("%+v %v", res, err)
	}
}

// ---- what the log says about a server that stays down ----

// A trouble that does not change is warned about once, not at every check: with the mails kept for as long as they are young
// enough, a server that is down for an hour would otherwise fill the log with the same line.
func TestAServerThatStaysDownIsWarnedAboutOnceAndAgainWhenTheTroubleChanges(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	r.mail.err, r.mail.failures = &mailer.Error{Phase: "connect", Hint: "the connection was refused (check smtp.host and smtp.port)"}, 1000
	run := func() { res, err := r.tick(); r.n.report(res, err); r.advance(time.Minute) } // what Run does with a check
	for range 5 {
		run()
	}
	if n := r.logLines("the notice of unread mail failed", "WARN"); n != 1 {
		t.Errorf("the same trouble at every check is warned about once, got %d:\n%s", n, r.log)
	}
	if n := r.logLines("the notice of unread mail failed", "DEBUG"); n != 4 {
		t.Errorf("and logged quietly at the other four checks, got %d", n)
	}
	r.add(min(11)) // the notice is about two mails now: another text
	run()
	if n := r.logLines("the notice of unread mail failed", "WARN"); n != 2 {
		t.Errorf("a trouble that changes is warned about again, got %d", n)
	}
	r.mail.failures = 0 // the server is back
	run()
	r.add(min(11))
	r.mail.failures = 1000 // and down again: a new trouble
	run()
	if n := r.logLines("the notice of unread mail failed", "WARN"); n != 3 {
		t.Errorf("a trouble that begins again after a calm check is warned about again, got %d:\n%s", n, r.log)
	}
}

// The mail server took the notice and the database cannot record it: the mail must not be told about twice because of that.
func TestANoticeThatWasSentIsNotSentAgainWhenTheRecordCouldNotBeMade(t *testing.T) {
	r := newRig(t)
	m := r.add(min(15))
	r.st.saveFails, r.st.saveOutcome = 1, model.NoticeSent
	res, err := r.tick()
	if err == nil || !strings.Contains(err.Error(), "recorded at the next check") || res.Sent != 1 || len(r.mail.sent) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	r.advance(time.Minute)
	if res, err := r.tick(); err != nil || res.Sent != 0 || len(r.mail.sent) != 1 {
		t.Errorf("the next check records it, and tells nobody again: %+v %v", res, err)
	}
	if r.st.decided[m.m.ID] != model.NoticeSent {
		t.Errorf("%v", r.st.decided)
	}
}

func TestADatabaseThatStaysDownEndsTheCheckBeforeAnythingIsSent(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	r.st.saveFails, r.st.saveOutcome = 2, model.NoticeSent
	_, _ = r.tick() // sent, the record fails
	r.add(min(15))
	r.advance(time.Minute)
	if _, err := r.tick(); err == nil { // still down: the record of the first is tried first, and ends the check
		t.Fatal("the database is down")
	}
	if len(r.mail.sent) != 1 {
		t.Errorf("a second notice went out while the first was not recorded: %d", len(r.mail.sent))
	}
	r.advance(time.Minute)
	if res, err := r.tick(); err != nil || res.Sent != 1 || len(r.mail.sent) != 2 {
		t.Errorf("%+v %v", res, err)
	}
	if r.mail.sent[1].subject != "MailLens: 1 unread · 1 封未读邮件" || strings.Contains(r.mail.sent[1].body, "Subject 1\n") {
		t.Errorf("the first mail was told about again:\n%s", r.mail.sent[1].body)
	}
}

func TestTheNoticesOfTheLastHourAreLimited(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	for range MaxNoticesPerHour {
		r.st.batches = append(r.st.batches, r.now.Add(-min(30)))
	}
	res, err := r.tick()
	if err != nil || !res.Braked || res.Sent != 0 || len(r.mail.sent) != 0 || r.opens.Load() != 0 {
		t.Fatalf("%+v %v: the limit stops the notice before it even connects to Outlook", res, err)
	}
	r.n.report(res, nil)
	r.n.report(res, nil)
	if r.logLines("limit of notices per hour", "WARN") != 1 {
		t.Errorf("the limit is said once:\n%s", r.log)
	}

	r.st.batches = r.st.batches[1:] // 29 in the last hour: one more may go
	if res, err := r.tick(); err != nil || res.Braked || res.Sent != 1 {
		t.Errorf("%+v %v", res, err)
	}

	r = newRig(t)
	r.add(min(15))
	for range MaxNoticesPerHour {
		r.st.batches = append(r.st.batches, r.now.Add(-min(61)))
	}
	if res, err := r.tick(); err != nil || res.Braked || res.Sent != 1 {
		t.Errorf("notices of more than an hour ago do not count: %+v %v", res, err)
	}
}

func TestAnotherProcessThatChecksAtTheSameTimeIsLeftAlone(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	r.st.locked = true
	res, err := r.tick()
	if err != nil || res != (Result{}) || r.opens.Load() != 0 || len(r.st.queries) != 0 || len(r.mail.sent) != 0 {
		t.Errorf("%+v %v", res, err)
	}
	r.st.locked, r.st.lockErr = false, errors.New("the database is down")
	if _, err := r.tick(); err == nil || len(r.st.queries) != 0 {
		t.Errorf("a lock that cannot be taken ends the check: %v", err)
	}
	r.st.lockErr, r.st.dueErr = nil, errors.New("the database is down")
	if _, err := r.tick(); err == nil || len(r.mail.sent) != 0 {
		t.Errorf("%v", err)
	}
}

// One mail that Outlook cannot answer for does not keep the others from being told about; it gets a try used up each time
// Outlook answers for other mail meanwhile, and is given up after three.
func TestAMailThatOutlookCannotAnswerForDoesNotHoldUpTheOthers(t *testing.T) {
	r := newRig(t)
	bad := r.add(min(40))
	r.w.errs[bad.m.EntryID] = errors.New("the item cannot be read")
	good := r.add(min(15))
	res, err := r.tick()
	if err != nil || res.Sent != 1 || res.Retry != 1 || r.st.decided[good.m.ID] != model.NoticeSent {
		t.Fatalf("%+v %v", res, err)
	}
	if _, ok := r.st.decided[bad.m.ID]; ok {
		t.Error("one try is not the end")
	}
	for i := 0; i < 2; i++ { // new mail comes in, Outlook answers for it, and not for the bad one
		r.add(min(12))
		r.advance(time.Minute)
		_, _ = r.tick()
	}
	if r.st.decided[bad.m.ID] != model.NoticeFailed {
		t.Errorf("after three checks in which Outlook answered for other mail: %v", r.st.decided)
	}
}

func TestWhenOutlookAnswersForNoMailNoTryIsUsedUp(t *testing.T) {
	r := newRig(t)
	for range 5 {
		m := r.add(min(15))
		r.w.errs[m.m.EntryID] = errors.New("Outlook is busy")
	}
	for i := range 6 {
		res, err := r.tick()
		if err != nil || res.Retry != 5 || res.Failed != 0 || res.Sent != 0 {
			t.Fatalf("check %d: %+v %v", i, res, err)
		}
		r.advance(time.Minute)
	}
	if len(r.st.decided) != 0 || len(r.n.tries) != 0 {
		t.Errorf("a failure of Outlook is not the fault of a mail: %v %v", r.st.decided, r.n.tries)
	}
	if len(r.w.asked) != 3*6 {
		t.Errorf("Outlook is asked three times in a row and then left alone for this check: %d questions in 6 checks", len(r.w.asked))
	}
	if r.logLines("Outlook cannot say", "WARN") != 1 {
		t.Errorf("one warning for one trouble:\n%s", r.log)
	}
}

func TestADryRunLooksAndCountsAndChangesNothing(t *testing.T) {
	r := newRig(t)
	r.n.DryRun = true
	r.w.own = "me@example.com"
	keep := r.add(min(15))
	read := r.add(min(15))
	r.w.unread[read.m.EntryID] = false
	gone := r.add(min(15))
	r.w.errs[gone.m.EntryID] = source.ErrGone
	r.add(min(15), subject("MailLens: 1 unread · 1 封未读邮件"))
	unsure := r.add(min(15))
	r.w.errs[unsure.m.EntryID] = errors.New("busy")
	res, err := r.tick()
	if err != nil || res.Due != 5 || res.Would != 1 || res.Read != 1 || res.Gone != 1 || res.Skipped != 1 || res.Retry != 1 || res.Sent != 0 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(r.mail.sent) != 0 || len(r.st.decided) != 0 || len(r.st.saves) != 0 || len(r.n.tries) != 0 {
		t.Errorf("a dry run sends nothing and records nothing: %v %v", r.st.saves, r.n.tries)
	}
	_ = keep
	// a second look finds the same
	if res2, _ := r.tick(); res2.Would != 1 || res2.Read != 1 {
		t.Errorf("%+v", res2)
	}
}

// A dry run is given no way to give a mail up (it counts no tries), but the guard is there for the day that changes.
func TestADryRunRecordsNothingNotEvenWhatIsGivenUp(t *testing.T) {
	r := newRig(t)
	r.n.DryRun = true
	r.n.giveUp(context.Background(), []int64{1, 2})
	if len(r.st.saves) != 0 || len(r.st.decided) != 0 {
		t.Errorf("a dry run records nothing: %v %v", r.st.saves, r.st.decided)
	}
	r.n.DryRun = false
	r.n.giveUp(context.Background(), []int64{1, 2})
	if len(r.st.saves) != 1 || r.st.decided[1] != model.NoticeFailed || r.st.decided[2] != model.NoticeFailed {
		t.Errorf("the notice itself records what it gave up: %v %v", r.st.saves, r.st.decided)
	}
}

// The notice cuts the text at the setting, whatever the database handed over (it reads more than is shown, because white
// space is squeezed out of what it reads), and with 0 it does not even read any.
func TestTheNoticeShowsNoMoreOfTheTextThanTheSettingsAllow(t *testing.T) {
	r := newRig(t)
	r.n.Set.ExcerptChars = 20
	r.add(min(15), func(m *fakeMsg) { m.body = strings.Repeat("abcdefghij", 50) })
	if res, err := r.tick(); err != nil || res.Sent != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if q := r.st.queries[len(r.st.queries)-1]; q.BodyChars != 20*excerptReadFactor {
		t.Errorf("the text is read as far as it can be shown and no further: %d characters", q.BodyChars)
	}
	body := r.mail.sent[0].body
	if !strings.Contains(body, "Text 正文: "+strings.Repeat("abcdefghij", 2)+"…\n") || strings.Contains(body, strings.Repeat("abcdefghij", 3)) {
		t.Errorf("the notice shows the first 20 characters of the text and no more:\n%s", body)
	}

	r = newRig(t)
	r.n.Set.ExcerptChars = 0
	r.add(min(15))
	if res, err := r.tick(); err != nil || res.Sent != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if q := r.st.queries[len(r.st.queries)-1]; q.BodyChars != 0 {
		t.Errorf("no text is asked for: %d", q.BodyChars)
	}
	if body := r.mail.sent[0].body; strings.Contains(body, "Text 正文") || strings.Contains(body, "Body of the mail") {
		t.Errorf("no text is shown:\n%s", body)
	}
}

// When the Inbox is asked for again and Outlook cannot say where it is, the one that is known is used, and the question is
// not asked again at every check (that would connect to Outlook every minute for nothing).
func TestAnInboxThatCannotBeFoundAgainKeepsTheKnownOneAndIsNotAskedForAtEveryCheck(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	if res, err := r.tick(); err != nil || res.Sent != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	r.w.inboxErr = errors.New("Outlook is busy")
	r.advance(min(31))
	r.add(min(15))
	if res, err := r.tick(); err != nil || res.Waiting || res.Sent != 1 {
		t.Fatalf("the Inbox that is known is used: %+v %v", res, err)
	}
	opens := r.opens.Load()
	for range 5 {
		r.advance(time.Minute)
		if _, err := r.tick(); err != nil {
			t.Fatal(err)
		}
	}
	if got := r.opens.Load(); got != opens {
		t.Errorf("Outlook was connected to %d more time(s) while nothing was due: the question about the Inbox waits for its time", got-opens)
	}
}

func TestTheInboxIsAskedForAgainAfterAWhileAndAMovedOneIsFollowed(t *testing.T) {
	r := newRig(t)
	_, _ = r.tick()
	if r.opens.Load() != 1 {
		t.Fatal("the first check finds the Inbox")
	}
	// the mailbox is renamed: the folder path begins with another name, and the sync indexes mail under it
	r.w.inbox.Path = `Mailbox - Renamed\Inbox`
	m := r.add(min(15), func(m *fakeMsg) { m.folder = `Mailbox - Renamed\Inbox` })
	r.advance(min(20))
	if res, _ := r.tick(); res.Sent != 0 || r.opens.Load() != 1 {
		t.Errorf("not yet: the Inbox is asked for every 30 minutes, %+v", res)
	}
	r.advance(min(11))
	res, err := r.tick()
	if err != nil || r.opens.Load() != 2 || r.st.queries[len(r.st.queries)-1].FolderPath != `Mailbox - Renamed\Inbox` {
		t.Fatalf("%+v %v %d connections", res, err, r.opens.Load())
	}
	_ = m

	// when Outlook cannot say any more, the Inbox that is known stays
	r.w.inboxErr = errors.New("busy")
	r.advance(min(31))
	r.add(min(15), func(m *fakeMsg) { m.folder = `Mailbox - Renamed\Inbox` })
	if res, err := r.tick(); err != nil || res.Waiting || res.Sent != 1 {
		t.Errorf("%+v %v", res, err)
	}
}

func TestNothingOfAMailReachesTheLogOrAnErrorText(t *testing.T) {
	r := newRig(t)
	r.w.own = "me@example.com"
	secret := func(m *fakeMsg) {
		m.m.Subject, m.m.SenderName, m.m.SenderEmail, m.body = "SECRET-SUBJECT", "Secret Person", "secret.sender@example.com", "SECRET-BODY"
	}
	r.add(min(15), secret)
	read := r.add(min(15), secret)
	r.w.unread[read.m.EntryID] = false
	gone := r.add(min(15), secret)
	r.w.errs[gone.m.EntryID] = source.ErrGone
	bad := r.add(min(15), secret)
	r.w.errs[bad.m.EntryID] = errors.New("the item cannot be read")
	r.mail.failures = 1
	r.mail.err = errors.New("550 5.1.1 <" + strings.ToUpper(noticeTo) + "> rejected, mail from " + noticeFrom + " and " + "me@example.com")
	run := func() { res, err := r.tick(); r.n.report(res, err) } // what Run does with a check
	run()
	r.advance(time.Minute)
	r.mail.err, r.mail.failures = &mailer.Error{Phase: "connect", Hint: "timed out"}, 1
	run() // the server cannot be used: the mails wait, and nothing of them is in what is logged either
	r.advance(time.Minute)
	run() // accepted this time
	r.openErr = errors.New("cannot connect to Outlook")
	r.add(min(15), secret)
	run()

	logged := r.log.String()
	for _, bad := range []string{"SECRET-SUBJECT", "secret.sender", "Secret Person", "SECRET-BODY", noticeTo, strings.ToUpper(noticeTo), noticeFrom, "me@example.com"} {
		if strings.Contains(logged, bad) {
			t.Errorf("the log holds %q:\n%s", bad, logged)
		}
	}
	if !strings.Contains(logged, "<address>") {
		t.Errorf("the addresses of an error text are taken out and say so:\n%s", logged)
	}
	if len(r.mail.sent) == 0 {
		t.Error("the scenario was meant to send a notice")
	}
}

func TestRunChecksUntilTheContextEndsAndNeverLogsTheAddress(t *testing.T) {
	r := newRig(t)
	r.add(min(15))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.n.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for r.opens.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop with its context")
	}
	if r.opens.Load() == 0 {
		t.Error("the first check is made at once")
	}
	if logged := r.log.String(); !strings.Contains(logged, "notice of unread mail is on") || strings.Contains(logged, noticeTo) || !strings.Contains(logged, "after_minutes=10") {
		t.Errorf("%s", logged)
	}
}

func TestTheAddressesAreTakenOutOfAnErrorTextWhateverTheirCase(t *testing.T) {
	n := &Notifier{Set: Settings{To: "Other@Example.com", Hide: []string{"maillens@example.com", ""}}}
	got := n.clean("550 <OTHER@example.COM> and maillens@example.com and Maillens@example.com; 测试 OTHER@example.com")
	if strings.Contains(strings.ToLower(got), "example.com") || strings.Count(got, "<address>") != 4 {
		t.Errorf("%q", got)
	}
	if got := n.clean("nothing to hide"); got != "nothing to hide" {
		t.Errorf("%q", got)
	}
}
