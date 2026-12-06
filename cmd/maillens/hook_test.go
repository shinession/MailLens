package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/mail"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"maillens/internal/config"
	"maillens/internal/hook"
	"maillens/internal/mailer"
	"maillens/internal/mailer/mailertest"
	"maillens/internal/version"
)

// writeConfig writes a configuration file for a test and returns its path.
func writeConfig(t *testing.T, json string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config", "maillens.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(json), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func smtpConfig(srv *mailertest.Server, enabled bool) string {
	return fmt.Sprintf(`{
		"smtp": {"host": %q, "port": %d, "security": "none", "from": "maillens@example.com"},
		"hooks": {"unread_notify": {"enabled": %v, "to": "jane.doe@example.com"}}
	}`, srv.Host, srv.Port, enabled)
}

func TestHookNeedsOneOfItsTwoFlags(t *testing.T) {
	for name, args := range map[string][]string{"none": {"hook"}, "both": {"hook", "-test", "-dry-run"}} {
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "-test or -dry-run") {
			t.Errorf("%s: %d %q", name, code, errOut.String())
		}
	}
}

func TestTheTestMailGoesThroughTheServerOfTheSettingsAndShowsNoAddress(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{})
	// the notice is off: the settings can be tried before it is switched on
	var out, errOut bytes.Buffer
	if code := run([]string{"hook", "-test", "-config", writeConfig(t, smtpConfig(srv, false))}, &out, &errOut); code != 0 {
		t.Fatalf("%d %q %q", code, out.String(), errOut.String())
	}
	got := srv.Messages()
	if len(got) != 1 || got[0].To[0] != "jane.doe@example.com" || got[0].From != "maillens@example.com" {
		t.Fatalf("%+v", got)
	}
	if !strings.Contains(got[0].Data, "X-MailLens-Notice: unread") {
		t.Errorf("%s", got[0].Data)
	}
	if strings.Contains(out.String()+errOut.String(), "jane.doe") || !strings.Contains(out.String(), "test mail sent") {
		t.Errorf("the address of the other mailbox is not printed: %q %q", out.String(), errOut.String())
	}
	msg, err := mail.ReadMessage(strings.NewReader(got[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(msg.Body)
	text, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
	if err != nil || !strings.Contains(string(text), "maillens "+version.Version) || strings.Contains(string(text), "From 发件人") {
		t.Errorf("the test mail holds the version and no mail: %v %q", err, text)
	}
}

func TestTheTestMailSaysWhatIsWrong(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{RejectRcpt: "550 5.1.1 <jane.doe@example.com>: Recipient address rejected"})
	var out, errOut bytes.Buffer
	if code := run([]string{"hook", "-test", "-config", writeConfig(t, smtpConfig(srv, true))}, &out, &errOut); code != 1 {
		t.Fatalf("%d", code)
	}
	if e := errOut.String(); !strings.Contains(e, "550") || !strings.Contains(e, "smtp to failed") || strings.Contains(e, "jane.doe") || strings.Contains(e, "Recipient") {
		t.Errorf("the code and the phase, and nothing the server said: %q", e)
	}
	if len(srv.Messages()) != 0 {
		t.Error("the mail was taken")
	}

	// settings that are not complete are said so before anything is sent
	out.Reset()
	errOut.Reset()
	cfg := writeConfig(t, `{"hooks": {"unread_notify": {"to": "jane.doe@example.com"}}}`)
	if code := run([]string{"hook", "-test", "-config", cfg}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "smtp.host") {
		t.Errorf("%d %q", code, errOut.String())
	}
	errOut.Reset()
	cfg = writeConfig(t, `{"smtp": {"host": "mail.example.com", "from": "maillens@example.com"}}`)
	if code := run([]string{"hook", "-test", "-config", cfg}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "hooks.unread_notify.to") {
		t.Errorf("%d %q", code, errOut.String())
	}
}

func TestTheNoticeRunsInServeOnlyWhenItIsOnAndTheProcessSyncs(t *testing.T) {
	cfg := config.Default()
	if noticeWanted(&cfg, true) {
		t.Error("the notice is off by default")
	}
	cfg.Hooks.UnreadNotify.Enabled = true
	if !noticeWanted(&cfg, true) {
		t.Error("on, and syncing")
	}
	if noticeWanted(&cfg, false) {
		t.Error("serve -no-sync only searches: a second process must not tell about the same mail, and it has no Outlook")
	}
}

func TestTheNotifierIsMadeFromTheSettingsAndNeverTellsAboutItsOwnAddresses(t *testing.T) {
	cfg := config.Default()
	cfg.Hooks.UnreadNotify = config.UnreadNotify{Enabled: true, To: "Jane.Doe@Example.com", AfterMinutes: 7, MaxAgeMinutes: 90, BodyChars: 123}
	cfg.SMTP = config.SMTP{Host: "smtp.example.com", Port: 587, Security: "starttls", User: "Login@Example.com", Password: "pw", From: "Maillens@example.com"}
	cfg.Auth.OwnerEmail = "owner@example.com"
	n := newUnreadNotifier(&cfg, nil, nil)
	s := n.Set
	if s.To != "Jane.Doe@Example.com" || s.After.Minutes() != 7 || s.MaxAge.Minutes() != 90 || s.ExcerptChars != 123 {
		t.Errorf("%+v", s)
	}
	// where the notice goes, where it comes from and the owner; the login of the mail server is not one of them (0.2.4)
	want := map[string]bool{"jane.doe@example.com": true, "maillens@example.com": true, "owner@example.com": true}
	if len(s.Never) != len(want) {
		t.Errorf("%v", s.Never)
	}
	for _, a := range s.Never {
		if !want[a] {
			t.Errorf("%q is not a lower case address of the notice or of the owner", a)
		}
	}
	// an empty owner is none
	cfg.Auth.OwnerEmail = ""
	if got := newUnreadNotifier(&cfg, nil, nil).Set.Never; len(got) != 2 {
		t.Errorf("%v", got)
	}
	if n.DryRun || n.Mail == nil || n.Open == nil {
		t.Error("a notifier that sends, with a mail server and a way to reach Outlook")
	}
}

// Until 0.2.3 the login of the mail server (smtp.user) was left out like an address of the notice. It is often a service account,
// and the owner's mail from it was never told about: an unread mail of it sat in the Inbox and nobody was told. Only the two
// addresses of the notice and the owner are left out, whatever the login looks like.
func TestTheLoginOfTheMailServerIsNotLeftOut(t *testing.T) {
	cfg := config.Default()
	cfg.Hooks.UnreadNotify = config.UnreadNotify{Enabled: true, To: "jane.doe@example.com", AfterMinutes: 10, MaxAgeMinutes: 120, BodyChars: 300}
	cfg.Auth.OwnerEmail = "owner@example.com"
	for _, login := range []string{"service@example.com", "Service@Example.com", " service@example.com ", "service"} {
		cfg.SMTP = config.SMTP{Host: "smtp.example.com", Port: 587, Security: "starttls", User: login, Password: "pw", From: "maillens@example.com"}
		never := newUnreadNotifier(&cfg, nil, nil).Set.Never
		if slices.Contains(never, strings.ToLower(strings.TrimSpace(login))) {
			t.Errorf("login %q: its mail is left out: %v", login, never)
		}
		if len(never) != 3 {
			t.Errorf("login %q: what is left out is the address the notice goes to, the one it comes from and the owner, and nothing else: %v", login, never)
		}
	}
}

// "maillens hook -dry-run" runs against the real index and the real Outlook, and promises to send nothing: its notifier has
// no mail server to send with, and records nothing.
func TestADryRunIsGivenNoMailServerAndRecordsNothing(t *testing.T) {
	cfg := config.Default()
	cfg.Hooks.UnreadNotify = config.UnreadNotify{Enabled: true, To: "jane.doe@example.com", AfterMinutes: 10, MaxAgeMinutes: 60, BodyChars: 300}
	cfg.SMTP = config.SMTP{Host: "smtp.example.com", Port: 587, Security: "starttls", From: "maillens@example.com"}

	n := newDryRunNotifier(&cfg, nil, nil)
	if !n.DryRun {
		t.Error("a dry run looks and counts and records nothing")
	}
	if _, isServer := n.Mail.(*mailer.Mailer); isServer || n.Mail == nil {
		t.Errorf("a dry run is not given a mail server: %T", n.Mail)
	}
	if err := n.Mail.Send(context.Background(), "jane.doe@example.com", "s", "b"); err == nil {
		t.Error("a send that is asked for anyway fails")
	}
	if n.Set.To != "jane.doe@example.com" || n.Set.After != 10*time.Minute || n.Set.MaxAge != 60*time.Minute || n.Set.ExcerptChars != 300 || n.Open == nil {
		t.Errorf("%+v: it looks at what the notice itself looks at", n.Set)
	}

	real := newUnreadNotifier(&cfg, nil, nil)
	if real.DryRun {
		t.Error("the notice itself is not a dry run")
	}
	if _, ok := real.Mail.(*mailer.Mailer); !ok {
		t.Errorf("the notice itself sends through the mail server of the settings: %T", real.Mail)
	}
}

func TestTheDryRunSaysWhatItFoundWithCountsOnly(t *testing.T) {
	n := config.UnreadNotify{AfterMinutes: 10, MaxAgeMinutes: 60}
	var b bytes.Buffer
	printDryRun(&b, n, hook.Result{Due: 5, Would: 2, Read: 1, Gone: 1, Skipped: 1, Retry: 3})
	for _, want := range []string{"nothing was sent", "10 to 60 minutes ago", ": 5\n", "still unread, so a notice would list them: 2", "read already: 1", "deleted in Outlook meanwhile: 1", "never told about", ": 1\n", "could not say for 3"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("%q is not in\n%s", want, b.String())
		}
	}
	b.Reset()
	printDryRun(&b, n, hook.Result{Waiting: true})
	if !strings.Contains(b.String(), "Outlook cannot be reached") || strings.Contains(b.String(), "still unread") {
		t.Errorf("%s", b.String())
	}
	b.Reset()
	printDryRun(&b, n, hook.Result{Braked: true})
	if !strings.Contains(b.String(), "no notice would go out") || !strings.Contains(b.String(), "30 notices") {
		t.Errorf("%s", b.String())
	}
}
