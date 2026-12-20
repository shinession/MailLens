// Package hook holds what the program does by itself when something happens to the mail. There is one hook so far, the
// notice of unread mail (hooks.unread_notify): the mail of the Inbox that is still unread some minutes after it was
// received is listed in a mail to another mailbox.
//
// It is the one place where text of the mail leaves this computer (AGENTS.md section 2), so it is narrow on purpose: off
// unless it is switched on in the settings, it sends to the one address of the settings, only the sender, the time, the
// subject and the start of the text of a message, never an attachment, only for the Inbox of the primary mailbox, and only
// once for a message. Every step that could tell more than it should is a test (unread_test.go).
package hook

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"maillens/internal/mailer"
	"maillens/internal/model"
	"maillens/internal/source"
	"maillens/internal/store"
)

// UnreadNotifyName is the name of the hook: its key in the settings and in the table of what it decided.
const UnreadNotifyName = "unread_notify"

const (
	// CheckEvery is how often the hook looks for mail that has waited long enough.
	CheckEvery = time.Minute
	// MaxMailsPerNotice is how many mails one notice lists; the others follow in the next one.
	MaxMailsPerNotice = 20
	// MaxNoticesPerHour stops the hook when it has sent that many notices in the last hour: a mail that comes back to this
	// mailbox (the other address forwards to it) would otherwise make a notice about the notice, again and again.
	MaxNoticesPerHour = 30
	// MaxAttempts is how many checks may fail for a mail before the hook gives it up: Outlook cannot say whether it is read
	// while it can for others, or the mail server refuses the notice itself (a permanent refusal of the text, or a failure
	// that is not known to be about the server). A server that cannot be used (it does not answer, the login or an address is
	// refused, a temporary answer) is no try: the mails wait and are told about when it takes a notice again, for as long as
	// they are young enough (Settings.MaxAge).
	MaxAttempts = 3
	// LoginRetryEvery is how long the hook leaves the server alone after it refused the login for good: the same user and
	// password can only be refused again, and a try every minute could lock the account or get the address blocked. The wait
	// ends with the process, so putting the settings right and starting maillens again tries at once.
	LoginRetryEvery = 30 * time.Minute

	inboxRefreshEvery = 30 * time.Minute
	// the start of the text is read for the notice as more characters than it shows: line breaks and quotes are squeezed out
	excerptReadFactor = 4
)

// Sender sends a plain text mail to one address (internal/mailer does).
type Sender interface {
	Send(ctx context.Context, to, subject, body string) error
}

// Relay has another program send the notice: the page of MailLens, for a client that has no mail server of its own (0.3.3).
// It is given the mails by their numbers in the index, not the text of a notice: the page writes the notice itself from its
// index, so it sends nothing that is not mail of the mailbox. An error that has the methods ServerTrouble and LoginRefused
// (as *mailer.Error has) says what the failure means for the mails, like an error of a Sender.
type Relay interface {
	// SendNotice has the notice sent. told is how many of the mails the notice listed. When it is fewer than it was given, the relay has decided about the
	// others itself and has recorded what it decided about all of them.
	SendNotice(ctx context.Context, to string, ids []int64, after time.Duration, excerptChars int) (told int, err error)
}

// ReadChars is how many characters of the start of the text of a mail are read for a notice that shows excerptChars of
// them: line breaks and quotes are squeezed out of the text before it is cut.
func ReadChars(excerptChars int) int { return max(excerptChars, 0) * excerptReadFactor }

// Settings are the numbers and the address of the hook, from the configuration.
type Settings struct {
	To           string
	After        time.Duration // how long a mail has to be unread
	MaxAge       time.Duration // mail that was received longer ago than this is never told about
	ExcerptChars int           // how much of the text of a mail the notice shows; 0 shows none
	// Hide are the addresses that must not get into a log with the text of an error: the one the notice goes to and the one it
	// comes from, and the address of the account. They do not decide what is told about (0.3.4, docs/adr/0002).
	Hide []string
}

// Notifier tells about unread mail. Run does it every minute; Tick is one such check.
type Notifier struct {
	Set   Settings
	Store store.Notices
	// Open connects to a running Outlook for one check; it never starts one. It is not called when the check has nothing
	// to ask. The check closes what it returns.
	Open func(ctx context.Context) (source.Watcher, error)
	// Mail sends the notice; when Relay is set, Relay has it sent instead and Mail is not used.
	Mail  Sender
	Relay Relay
	Log   *slog.Logger
	// Checked, when set, is told the outcome of every check of Run (the window of the client shows it).
	Checked func(Result, error)
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// DryRun makes a check look and count but send and record nothing.
	DryRun bool

	mu       sync.Mutex // one check at a time
	inbox    source.Folder
	inboxAt  time.Time
	own      string        // the account's own address, as Outlook says (kept out of the logs)
	tries    map[int64]int // the checks that could not deal with a mail
	unsaved  []int64       // told about, but the decision is not recorded yet: they are not told about again
	problem  string        // the last trouble that was logged, so that a repeated one is not logged at every check
	troubled bool
	braked   bool
	// loginHold is the time before which no notice is sent because the server refused the login for good (LoginRetryEvery)
	loginHold time.Time
}

// Result says what a check did.
type Result struct {
	Due     int  // mails that waited long enough and are unread in the index
	Would   int  // of them, the ones a notice would be about (dry run only)
	Sent    int  // told about in a notice that the server took
	Read    int  // Outlook said they are read
	Gone    int  // moved or deleted in Outlook meanwhile
	Skipped int  // notices of MailLens itself that came back, and what a relay left out
	Failed  int  // given up after MaxAttempts
	Retry   int  // left for the next check
	Waiting bool // Outlook could not be reached, or could not say where the Inbox is
	Braked  bool // the notices of the last hour reached MaxNoticesPerHour
}

func (n *Notifier) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

// Run checks every CheckEvery until ctx ends.
func (n *Notifier) Run(ctx context.Context) {
	n.Log.Info("notice of unread mail is on", "after_minutes", int(n.Set.After/time.Minute), "max_age_minutes", int(n.Set.MaxAge/time.Minute),
		"text_chars", n.Set.ExcerptChars)
	for {
		res, err := n.Tick(ctx)
		if ctx.Err() != nil {
			return
		}
		n.report(res, err)
		if n.Checked != nil {
			n.Checked(res, err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(CheckEvery):
		}
	}
}

func (n *Notifier) report(res Result, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		n.trouble("the notice of unread mail failed", err)
	}
	if res.Braked && !n.braked {
		n.Log.Warn("no notice is sent: the limit of notices per hour is reached", "limit", MaxNoticesPerHour)
	}
	n.braked = res.Braked
	if res.Sent+res.Read+res.Gone+res.Skipped+res.Failed > 0 {
		n.Log.Info("unread mail checked", "told_about", res.Sent, "read_meanwhile", res.Read, "gone", res.Gone, "skipped", res.Skipped,
			"given_up", res.Failed, "left_for_the_next_check", res.Retry)
	}
}

// trouble logs a problem when it begins and when its text changes, and quietly when it stays the same: Outlook that is closed
// is a normal state, and every check would say so. The text of the error is never an address or a subject: the errors of the
// mailer carry a code and a phase, and Outlook's say what failed.
func (n *Notifier) trouble(what string, err error) {
	n.troubled = true
	text := n.clean(strings.Join(strings.Fields(err.Error()), " "))
	if key := what + ": " + text; n.problem != key {
		n.Log.Warn(what, "error", text)
		n.problem = key
		return
	}
	n.Log.Debug(what, "error", text)
}

// clean takes the addresses that the hook knows out of a text that is about to be logged: what produced the error may have
// put one in (the answer of a mail server repeats the address it refused), and an address is not written to a log.
func (n *Notifier) clean(text string) string {
	for _, a := range append([]string{n.Set.To, n.own}, n.Set.Hide...) {
		if a == "" {
			continue
		}
		text = regexp.MustCompile(`(?i)`+regexp.QuoteMeta(a)).ReplaceAllString(text, "<address>")
	}
	return text
}

// Tick is one check: it takes the mail that has waited long enough, asks Outlook which of it is still unread, sends one
// notice about that and records what it decided. It returns an error for what the next check should hear about again
// (the database, the server); Outlook that cannot be reached is no error, it is a Result with Waiting.
func (n *Notifier) Tick(ctx context.Context) (Result, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.troubled = false
	res, err := n.tick(ctx)
	if err != nil {
		n.troubled = true // report logs it after this: the same error at the next check is not a new trouble
	}
	if !n.troubled {
		n.problem = ""
	}
	return res, err
}

func (n *Notifier) tick(ctx context.Context) (Result, error) {
	var res Result
	release, err := n.Store.LockNotices(ctx, UnreadNotifyName)
	if errors.Is(err, store.ErrLocked) {
		return res, nil // another process is checking: it tells, this one does not
	}
	if err != nil {
		return res, err
	}
	defer release()

	now := n.now()
	if err := n.settle(ctx); err != nil {
		return res, err
	}
	sent, err := n.Store.NoticesSent(ctx, UnreadNotifyName, now.Add(-time.Hour))
	if err != nil {
		return res, err
	}
	if sent >= MaxNoticesPerHour {
		res.Braked = true
		return res, nil
	}

	due, err := n.due(ctx, now)
	if err != nil {
		return res, err
	}
	refresh := n.inbox.Path == "" || now.Sub(n.inboxAt) >= inboxRefreshEvery
	if len(due) == 0 && !refresh {
		return res, nil // nothing to ask Outlook: it is not even connected to
	}

	w, err := n.Open(ctx)
	if err != nil {
		res.Waiting = n.inbox.Path == "" || len(due) > 0
		n.trouble("waiting for Outlook", err)
		return res, nil
	}
	defer w.Close()

	if refresh {
		f, err := w.Inbox(ctx)
		switch {
		case err != nil && n.inbox.Path == "":
			res.Waiting = true
			n.trouble("cannot find the Inbox of the mailbox", err)
			return res, nil
		case err != nil: // the one that is known stays: it is asked for again at the next refresh
			n.inboxAt = now
		default:
			n.inboxAt = now
			if f.StoreKey != n.inbox.StoreKey || f.Path != n.inbox.Path {
				n.inbox = f
				if due, err = n.due(ctx, now); err != nil {
					return res, err
				}
			}
		}
		if own := w.OwnAddress(ctx); own != "" {
			n.own = own
		}
	}

	res.Due = len(due)
	var asked []model.NoticeMail
	var skipped []int64
	for _, m := range due {
		if IsNotice(m.Subject) { // the only mail that is not told about: a notice about a notice would go round for ever
			skipped = append(skipped, m.ID)
			continue
		}
		asked = append(asked, m)
	}

	// What the index says is as old as the last sync, so Outlook is asked about every mail that is about to be told about.
	var keep []model.NoticeMail
	var read, gone, unsure []int64
	answered, failed := 0, 0
asking:
	for i, m := range asked {
		unread, err := w.Unread(ctx, m.StoreKey, m.EntryID)
		switch {
		case errors.Is(err, source.ErrGone):
			gone = append(gone, m.ID)
			delete(n.tries, m.ID)
		case err != nil:
			n.trouble("Outlook cannot say whether a mail is read", err)
			unsure = append(unsure, m.ID)
			if failed++; answered == 0 && failed >= 3 {
				res.Retry += len(asked) - i - 1 // three questions failed and none was answered: Outlook is not answering, the rest is left for the next check
				break asking
			}
			continue
		case !unread:
			read = append(read, m.ID)
			delete(n.tries, m.ID)
		default:
			keep = append(keep, m) // its tries stay: a notice that the server refuses counts them too
		}
		answered++
	}
	// A mail that Outlook could not answer for, while it did for others, has a problem of its own: a try is counted and the
	// mail is given up when the tries are used up. When nothing could be answered Outlook is the problem, and no try is used.
	var gaveUp []int64
	for _, id := range unsure {
		switch {
		case answered > 0 && n.tried(id):
			gaveUp = append(gaveUp, id)
		default:
			res.Retry++
		}
	}
	n.giveUp(ctx, gaveUp)
	res.Failed += len(gaveUp)

	res.Skipped, res.Read, res.Gone = len(skipped), len(read), len(gone)
	for _, d := range []struct {
		outcome string
		ids     []int64
	}{{model.NoticeSkipped, skipped}, {model.NoticeRead, read}, {model.NoticeGone, gone}} {
		if err := n.decide(ctx, d.outcome, d.ids); err != nil {
			return res, err
		}
	}
	if len(keep) == 0 {
		return res, nil
	}
	if n.DryRun {
		res.Would = len(keep)
		return res, nil
	}
	return n.send(ctx, keep, res)
}

// tried counts one more check that could not deal with a mail, and says whether the tries are used up. A dry run counts
// nothing.
func (n *Notifier) tried(id int64) bool {
	if n.DryRun {
		return false
	}
	if n.tries == nil {
		n.tries = map[int64]int{}
	}
	n.tries[id]++
	return n.tries[id] >= MaxAttempts
}

// giveUp records mails whose tries are used up: they are not looked at again. A record that cannot be made leaves them to be
// tried again, and given up again.
func (n *Notifier) giveUp(ctx context.Context, ids []int64) {
	if len(ids) == 0 || n.DryRun {
		return
	}
	if err := n.Store.SaveNotices(ctx, UnreadNotifyName, model.NoticeFailed, ids); err != nil {
		n.trouble("mails that were given up could not be recorded", err)
		return
	}
	for _, id := range ids {
		delete(n.tries, id)
	}
	n.Log.Error("mails were given up: the checks that tell about them failed too often", "mails", len(ids), "tries", MaxAttempts)
}

// due returns the mail the hook may tell about, from the index: unread, in the Inbox, old enough, young enough, and with no
// decision yet. It is empty until the Inbox is known.
func (n *Notifier) due(ctx context.Context, now time.Time) ([]model.NoticeMail, error) {
	if n.inbox.Path == "" {
		return nil, nil
	}
	chars := ReadChars(n.Set.ExcerptChars)
	if n.Relay != nil {
		chars = 0 // the relay writes the notice from its own index: the text of the mail is not needed here
	}
	mails, err := n.Store.UnreadDue(ctx, model.AllMail(), model.NoticeQuery{
		Hook: UnreadNotifyName, StoreKey: n.inbox.StoreKey, FolderPath: n.inbox.Path,
		ReceivedBefore: now.Add(-n.Set.After), ReceivedAfter: now.Add(-n.Set.MaxAge),
		BodyChars: chars, Limit: MaxMailsPerNotice,
	})
	return mails, err
}

func (n *Notifier) decide(ctx context.Context, outcome string, ids []int64) error {
	if n.DryRun || len(ids) == 0 {
		return nil
	}
	return n.Store.SaveNotices(ctx, UnreadNotifyName, outcome, ids)
}

// settle records the notices that were sent while the database could not take the record: until they are recorded the
// mail they were about must not be told about again.
func (n *Notifier) settle(ctx context.Context) error {
	if len(n.unsaved) == 0 {
		return nil
	}
	if err := n.Store.SaveNotices(ctx, UnreadNotifyName, model.NoticeSent, n.unsaved); err != nil {
		return err
	}
	n.unsaved = nil
	return nil
}

// failureOf says what a failed send means for the mails it was about: whether the server or the settings are to blame and not
// the mails (no try is used, the mails wait), and whether the server refused the login for good (the server is left alone for a
// while). An error that is not known to be about the server counts as the mail's own: a failure that repeats for ever must end.
// The errors of the mailer say it, and so do those of a Relay that has the same two methods.
func failureOf(err error) (serverTrouble, loginRefused bool) {
	var e mailFailure
	if !errors.As(err, &e) {
		return false, false
	}
	return e.ServerTrouble(), e.LoginRefused()
}

// mailFailure is an error that says what it means for the mails (*mailer.Error, and the errors of a Relay).
type mailFailure interface {
	error
	ServerTrouble() bool
	LoginRefused() bool
}

var _ mailFailure = (*mailer.Error)(nil)

// send sends one notice about the mails and records that they were told about.
func (n *Notifier) send(ctx context.Context, keep []model.NoticeMail, res Result) (Result, error) {
	if n.now().Before(n.loginHold) {
		res.Retry += len(keep) // the server refused the login a while ago: it is left alone until the time is up
		return res, nil
	}
	ids := make([]int64, len(keep))
	for i, m := range keep {
		ids[i] = m.ID
	}
	var err error
	told := len(ids)
	if n.Relay != nil {
		told, err = n.Relay.SendNotice(ctx, n.Set.To, ids, n.Set.After, n.Set.ExcerptChars)
	} else {
		subject, body := Compose(keep, n.Set.After, n.Set.ExcerptChars)
		err = n.Mail.Send(ctx, n.Set.To, subject, body)
	}
	if err != nil {
		trouble, refused := failureOf(err)
		what := fmt.Sprintf("the notice about %d unread mail(s) was not sent", len(ids))
		if refused {
			n.loginHold = n.now().Add(LoginRetryEvery)
			what += fmt.Sprintf(" and the login is not tried again for %d minutes", int(LoginRetryEvery/time.Minute))
		}
		if trouble {
			// the server or the settings, not these mails: they keep their tries and are told about when the server takes a
			// notice again, if they are still young enough (an older mail is never told about)
			res.Retry += len(ids)
			return res, fmt.Errorf("%s: %w", what, err)
		}
		var gaveUp []int64
		for _, id := range ids {
			if n.tried(id) {
				gaveUp = append(gaveUp, id)
			} else {
				res.Retry++
			}
		}
		n.giveUp(ctx, gaveUp)
		res.Failed += len(gaveUp)
		return res, fmt.Errorf("%s: %w", what, err)
	}
	for _, id := range ids {
		delete(n.tries, id)
	}
	res.Sent = told
	if told < len(ids) {
		res.Skipped += len(ids) - told // the relay has recorded which ones it told about and which it left out
		return res, nil
	}
	if err := n.Store.SaveNotices(ctx, UnreadNotifyName, model.NoticeSent, ids); err != nil {
		n.unsaved = append(n.unsaved, ids...)
		return res, fmt.Errorf("the notice was sent and is recorded at the next check, not now: %w", err)
	}
	return res, nil
}
