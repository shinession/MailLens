package mailer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"testing"
	"time"

	"maillens/internal/mailer/mailertest"
)

const (
	from = "maillens@example.com"
	to   = "jane.doe@example.com"
)

func newMailer(srv *mailertest.Server, security, user, pass string, trust *x509.CertPool) *Mailer {
	m := New(Settings{Host: srv.Host, Port: srv.Port, Security: security, User: user, Password: pass, From: from})
	if trust != nil {
		m.tlsConfig = &tls.Config{RootCAs: trust}
	}
	m.timeout = 10 * time.Second
	return m
}

func send(t *testing.T, m *Mailer) error {
	t.Helper()
	return m.Send(context.Background(), to, "MailLens: 1 unread", "text")
}

// parse reads a mail that the server took, and returns its header, and its text after the base64 is undone.
func parse(t *testing.T, data string) (mail.Header, string) {
	t.Helper()
	msg, err := mail.ReadMessage(strings.NewReader(data))
	if err != nil {
		t.Fatalf("the mail does not parse: %v\n%s", err, data)
	}
	raw, err := io.ReadAll(msg.Body)
	if err != nil {
		t.Fatal(err)
	}
	text, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(raw)), ""))
	if err != nil {
		t.Fatalf("the text is not base64: %v", err)
	}
	return msg.Header, string(text)
}

func TestTheMailArrivesWholeAndWellFormed(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{})
	m := newMailer(srv, "none", "", "", nil)
	m.now = func() time.Time { return time.Date(2026, 12, 4, 9, 30, 0, 0, time.FixedZone("x", 8*3600)) }

	subject := "MailLens: 3 unread · 3 封未读邮件"
	// what a notice can hold: Chinese, a long line, lines made of dots (the end of the data in SMTP), blank lines, a tab
	body := "Unread for 10 minutes or more\n超过 10 分钟未读\n\n.\n..\n.hidden\n" + strings.Repeat("长行 long ", 400) + "\n\tindented\n"
	if err := m.Send(context.Background(), to, subject, body); err != nil {
		t.Fatal(err)
	}
	got := srv.Messages()
	if len(got) != 1 {
		t.Fatalf("%d mails", len(got))
	}
	if got[0].From != from || len(got[0].To) != 1 || got[0].To[0] != to {
		t.Errorf("the envelope: %q -> %q", got[0].From, got[0].To)
	}
	h, text := parse(t, got[0].Data)
	if text != body {
		t.Errorf("the text changed on its way (%d bytes in, %d out)", len(body), len(text))
	}
	if a, err := mail.ParseAddress(h.Get("From")); err != nil || a.Name != "MailLens" || a.Address != from {
		t.Errorf("From: %q %v", h.Get("From"), err)
	}
	if a, err := mail.ParseAddress(h.Get("To")); err != nil || a.Address != to {
		t.Errorf("To: %q %v", h.Get("To"), err)
	}
	if s, err := new(mime.WordDecoder).DecodeHeader(h.Get("Subject")); err != nil || s != subject {
		t.Errorf("Subject: %q (%q) %v", h.Get("Subject"), s, err)
	}
	headers, _, _ := strings.Cut(got[0].Data, "\r\n\r\n")
	for i := 0; i < len(headers); i++ {
		if headers[i] > 127 {
			t.Error("a subject with Chinese is sent as encoded words: the header holds ASCII only")
			break
		}
	}
	if ct := h.Get("Content-Type"); ct != "text/plain; charset=UTF-8" || h.Get("Content-Transfer-Encoding") != "base64" || h.Get("MIME-Version") != "1.0" {
		t.Errorf("the kind of the text: %q %q", ct, h.Get("Content-Transfer-Encoding"))
	}
	if h.Get("Auto-Submitted") != "auto-generated" || h.Get("X-MailLens-Notice") != "unread" {
		t.Errorf("a mail made by a program says so: %v", h)
	}
	if d, err := mail.ParseDate(h.Get("Date")); err != nil || !d.Equal(m.now()) {
		t.Errorf("Date: %q %v", h.Get("Date"), err)
	}
	if id := h.Get("Message-ID"); !strings.HasPrefix(id, "<") || !strings.HasSuffix(id, "@example.com>") {
		t.Errorf("Message-ID %q comes from the domain of the sender", id)
	}
	for _, line := range strings.Split(got[0].Data, "\r\n") {
		if len(line) > 998 {
			t.Errorf("a line of %d characters is longer than SMTP allows", len(line))
		}
	}
}

func TestEveryMailHasAnIdOfItsOwn(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{})
	m := newMailer(srv, "none", "", "", nil)
	for range 2 {
		if err := send(t, m); err != nil {
			t.Fatal(err)
		}
	}
	got := srv.Messages()
	a, _ := parse(t, got[0].Data)
	b, _ := parse(t, got[1].Data)
	if a.Get("Message-ID") == b.Get("Message-ID") {
		t.Errorf("two mails with the id %q", a.Get("Message-ID"))
	}
}

func TestStartTLSIsDoneBeforeTheLoginAndTheMail(t *testing.T) {
	cfg, trust := mailertest.SelfSigned(t)
	srv := mailertest.New(t, mailertest.Options{TLS: cfg, StartTLS: true, Auth: []string{"PLAIN", "LOGIN"}, User: "maillens@example.com", Pass: "s3cret"})
	if err := send(t, newMailer(srv, "starttls", "maillens@example.com", "s3cret", trust)); err != nil {
		t.Fatal(err)
	}
	got := srv.Messages()
	if len(got) != 1 || !got[0].TLS || got[0].AuthUser != "maillens@example.com" {
		t.Errorf("the mail came after TLS and a login: %+v", got)
	}
	if n := srv.LoginsInTheClear(); n != 0 {
		t.Errorf("%d login(s) were tried before the connection was encrypted", n)
	}
}

func TestTLSFromTheFirstByteAndTheLoginThatOnlySomeServersOffer(t *testing.T) {
	cfg, trust := mailertest.SelfSigned(t)
	// an older Exchange offers LOGIN and not PLAIN
	srv := mailertest.New(t, mailertest.Options{TLS: cfg, Implicit: true, Auth: []string{"LOGIN"}, User: "u", Pass: "p w"})
	if err := send(t, newMailer(srv, "tls", "u", "p w", trust)); err != nil {
		t.Fatal(err)
	}
	if got := srv.Messages(); len(got) != 1 || !got[0].TLS || got[0].AuthUser != "u" {
		t.Errorf("%+v", got)
	}
}

func TestAServerThatOffersNoLoginThatTheProgramCanDoIsSaidSo(t *testing.T) {
	cfg, trust := mailertest.SelfSigned(t)
	srv := mailertest.New(t, mailertest.Options{TLS: cfg, Implicit: true, Auth: []string{"NTLM", "GSSAPI"}, User: "u", Pass: "p"})
	err := send(t, newMailer(srv, "tls", "u", "p", trust))
	var e *Error
	if !errors.As(err, &e) || e.Phase != "auth" || !strings.Contains(e.Error(), "NTLM") || len(srv.Messages()) != 0 {
		t.Errorf("%v", err)
	}
	srv = mailertest.New(t, mailertest.Options{TLS: cfg, Implicit: true}) // no AUTH at all
	if err := send(t, newMailer(srv, "tls", "u", "p", trust)); !errors.As(err, &e) || e.Phase != "auth" {
		t.Errorf("a server that has no login: %v", err)
	}
}

// A password must not go over a connection that is not encrypted, whatever the server offers. The standard library refuses
// for PLAIN (outside this computer), and LOGIN, which it does not have, refuses the same way here.
func TestAPasswordIsNeverSentOverAConnectionThatIsNotEncrypted(t *testing.T) {
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		srv := mailertest.New(t, mailertest.Options{Auth: []string{mech}, AuthAlways: true, User: "u", Pass: "p"})
		conn, err := net.Dial("tcp", net.JoinHostPort(srv.Host, strconv.Itoa(srv.Port)))
		if err != nil {
			t.Fatal(err)
		}
		// the server of this test is on this computer, so the program is told that it is another one: that is the case
		// the rule is for
		c, err := smtp.NewClient(conn, "mail.example.com")
		if err != nil {
			t.Fatal(err)
		}
		m := New(Settings{Host: "mail.example.com", Port: 25, Security: "none", User: "u", Password: "p", From: from})
		a, err := m.auth(c)
		if err != nil {
			t.Fatalf("%s: %v", mech, err)
		}
		if err := c.Auth(a); err == nil || !strings.Contains(err.Error(), "unencrypted connection") {
			t.Errorf("%s: the login must be refused before anything is sent: %v", mech, err)
		}
		_ = c.Close()
		if n := srv.LoginsInTheClear(); n != 0 {
			t.Errorf("%s: the server saw %d login(s) in the clear", mech, n)
		}
		if h := explain(errors.New("unencrypted connection")); !strings.Contains(h, "password was not sent") {
			t.Errorf("hint %q", h)
		}
	}
}

func TestAClientThatCannotEncryptDoesNotFallBackToTheClear(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{Auth: []string{"PLAIN"}, AuthAlways: true, User: "u", Pass: "p"}) // no STARTTLS
	err := send(t, newMailer(srv, "starttls", "u", "p", nil))
	var e *Error
	if !errors.As(err, &e) || e.Phase != "tls" || !strings.Contains(e.Error(), "STARTTLS") {
		t.Errorf("%v", err)
	}
	if srv.LoginsInTheClear() != 0 || len(srv.Messages()) != 0 {
		t.Error("nothing may be sent, and no password, when the connection cannot be encrypted")
	}
}

// What an error says is logged: the address that a server repeats in its answer is not in it.
func TestAnErrorHoldsTheCodeAndThePhaseAndNothingTheServerSaid(t *testing.T) {
	cases := map[string]struct {
		opt          mailertest.Options
		user, pass   string
		phase, enh   string
		code         int
		mustNotShow  []string
		serverSaidIt string
	}{
		"the recipient is refused": {
			opt:   mailertest.Options{RejectRcpt: "550 5.1.1 <jane.doe@example.com>: Recipient address rejected: User unknown in virtual mailbox table"},
			phase: "to", code: 550, enh: "5.1.1", mustNotShow: []string{"jane", "example.com", "Recipient", "virtual"},
		},
		"the data is refused": {
			opt:   mailertest.Options{RejectData: "554 5.3.4 Message too big for <maillens@example.com>"},
			phase: "data", code: 554, enh: "5.3.4", mustNotShow: []string{"maillens", "too big"},
		},
		"a temporary failure": {
			opt:   mailertest.Options{RejectRcpt: "451 4.7.1 Greylisted, try again"},
			phase: "to", code: 451, enh: "4.7.1", mustNotShow: []string{"Greylisted"},
		},
		"an answer without an enhanced code": {
			opt:   mailertest.Options{RejectRcpt: "550 no such user jane.doe@example.com"},
			phase: "to", code: 550, mustNotShow: []string{"jane", "no such user"},
		},
	}
	for name, c := range cases {
		srv := mailertest.New(t, c.opt)
		err := send(t, newMailer(srv, "none", "", "", nil))
		var e *Error
		if !errors.As(err, &e) || e.Phase != c.phase || e.Code != c.code || e.Enhanced != c.enh {
			t.Errorf("%s: %+v (%v)", name, e, err)
			continue
		}
		for _, bad := range c.mustNotShow {
			if strings.Contains(err.Error(), bad) {
				t.Errorf("%s: the error text %q repeats %q of the server's answer", name, err.Error(), bad)
			}
		}
		if len(srv.Messages()) != 0 {
			t.Errorf("%s: a refused mail was taken", name)
		}
	}
}

func TestARefusedLoginSaysSoWithoutTheNameOrThePassword(t *testing.T) {
	cfg, trust := mailertest.SelfSigned(t)
	srv := mailertest.New(t, mailertest.Options{TLS: cfg, Implicit: true, Auth: []string{"PLAIN"}, User: "right-user", Pass: "right-pass"})
	err := send(t, newMailer(srv, "tls", "wrong-user", "wrong-pass", trust))
	var e *Error
	if !errors.As(err, &e) || e.Phase != "auth" || e.Code != 535 || e.Enhanced != "5.7.8" {
		t.Fatalf("%+v %v", e, err)
	}
	for _, bad := range []string{"wrong-user", "wrong-pass", "right-user"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("the error text %q holds %q", err.Error(), bad)
		}
	}
	if len(srv.Messages()) != 0 {
		t.Error("a mail was taken without a login")
	}
}

func TestACertificateThatIsNotTrustedStopsTheConversation(t *testing.T) {
	cfg, _ := mailertest.SelfSigned(t)
	srv := mailertest.New(t, mailertest.Options{TLS: cfg, StartTLS: true, Auth: []string{"PLAIN"}, User: "u", Pass: "p"})
	err := send(t, newMailer(srv, "starttls", "u", "p", nil)) // the system's roots do not know this certificate
	var e *Error
	if !errors.As(err, &e) || e.Phase != "tls" || !strings.Contains(e.Hint, "not trusted") {
		t.Fatalf("%+v %v", e, err)
	}
	if strings.Contains(err.Error(), "127.0.0.1") || len(srv.Messages()) != 0 || srv.LoginsInTheClear() != 0 {
		t.Errorf("nothing was sent, and the text of the error does not name the server: %q", err.Error())
	}
}

func TestTLSOnAPortThatSpeaksPlainTextIsSaidSo(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{})
	err := send(t, newMailer(srv, "tls", "", "", nil))
	var e *Error
	if !errors.As(err, &e) || e.Phase != "tls" || !strings.Contains(e.Hint, "does not speak TLS") {
		t.Errorf("%+v %v", e, err)
	}
}

func TestAHeaderCannotBeMadeByTheTextOfAMail(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{})
	m := newMailer(srv, "none", "", "", nil)
	for name, c := range map[string][3]string{
		"a subject with a header":   {to, "unread\r\nBcc: evil@example.com", "x"},
		"a subject with a new line": {to, "unread\nBcc: evil@example.com", "x"},
		"an address with a header":  {to + "\r\nBcc: evil@example.com", "unread", "x"},
	} {
		// refused for the line break itself: an address with one is also no address, but the mail is not even parsed
		if err := m.Send(context.Background(), c[0], c[1], c[2]); err == nil || !strings.Contains(err.Error(), "line break") {
			t.Errorf("%s: it must be refused because of the line break: %v", name, err)
		}
	}
	bad := New(Settings{Host: srv.Host, Port: srv.Port, Security: "none", From: from + "\nBcc: evil@example.com"})
	if err := bad.Send(context.Background(), to, "s", "x"); err == nil || !strings.Contains(err.Error(), "line break") {
		t.Errorf("a sender address with a line break must be refused because of it: %v", err)
	}
	if srv.Connections() != 0 {
		t.Errorf("%d connection(s): a refused mail is not even started", srv.Connections())
	}
	// a line separator that is not a line break in SMTP is no header either: it is encoded with the rest of the subject
	if err := m.Send(context.Background(), to, "a Bcc: evil@example.com", "x"); err != nil {
		t.Fatal(err)
	}
	h, _ := parse(t, srv.Messages()[0].Data)
	if h.Get("Bcc") != "" {
		t.Error("a Bcc header was made")
	}
	for _, a := range []string{"not an address", "", "a@b@c"} {
		if err := m.Send(context.Background(), a, "s", "x"); err == nil {
			t.Errorf("%q is not an address", a)
		}
	}
}

// The headers of the mail are made from the addresses that were parsed, not from the text that was given: a name that comes
// with an address is not copied into them, and the envelope holds the bare addresses.
func TestTheAddressesOfTheMailAreWrittenAsAddressesAndNothingElse(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{})
	m := New(Settings{Host: srv.Host, Port: srv.Port, Security: "none", From: "Notice Robot <" + from + ">"})
	m.timeout = 10 * time.Second
	if err := m.Send(context.Background(), "Jane the Reader <"+to+">", "s", "x"); err != nil {
		t.Fatal(err)
	}
	got := srv.Messages()
	if len(got) != 1 || got[0].From != from || len(got[0].To) != 1 || got[0].To[0] != to {
		t.Fatalf("the envelope holds the bare addresses: %+v", got)
	}
	h, _ := parse(t, got[0].Data)
	if h.Get("To") != "<"+to+">" {
		t.Errorf("To: %q", h.Get("To"))
	}
	if a, err := mail.ParseAddress(h.Get("From")); err != nil || a.Name != "MailLens" || a.Address != from {
		t.Errorf("From: %q %v: the name is the program's own, not the one of the settings", h.Get("From"), err)
	}
}

func TestAConnectionThatIsRefusedIsSaidSoWithoutNamingTheServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close() // nothing listens there now
	m := New(Settings{Host: "127.0.0.1", Port: port, Security: "none", From: from})
	m.timeout = 5 * time.Second
	err = send(t, m)
	var e *Error
	if !errors.As(err, &e) || e.Phase != "connect" || !strings.Contains(e.Hint, "refused") {
		t.Fatalf("%+v %v", e, err)
	}
	if strings.Contains(err.Error(), "127.0.0.1") || strings.Contains(err.Error(), strconv.Itoa(port)) {
		t.Errorf("the address of the server is in %q", err.Error())
	}
}

func TestAServerThatNeverAnswersIsGivenUpOn(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{Silent: true})
	m := newMailer(srv, "none", "", "", nil)
	m.timeout = 300 * time.Millisecond
	start := time.Now()
	err := send(t, m)
	var e *Error
	if !errors.As(err, &e) || e.Phase != "connect" || e.Hint != "timed out" {
		t.Errorf("%+v %v", e, err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it waited %s", took)
	}
}

func TestACancelledContextEndsAConversationThatWaits(t *testing.T) {
	srv := mailertest.New(t, mailertest.Options{Silent: true})
	m := newMailer(srv, "none", "", "", nil) // a timeout of ten seconds: the context ends it sooner
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(150 * time.Millisecond); cancel() }()
	start := time.Now()
	err := m.Send(ctx, to, "s", "x")
	if !errors.Is(err, context.Canceled) {
		t.Errorf("%v", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("it waited %s", took)
	}
}

func TestTheNameOfThisComputerGoesToTheServerInTheCharactersOfAHostName(t *testing.T) {
	for in, want := range map[string]string{
		"OFFICE-PC01":  "OFFICE-PC01",
		"my_pc (1)":    "my-pc--1-",
		"pc.example.c": "pc.example.c",
		"测试":           "localhost", // nothing usable is left
		"---":          "localhost",
	} {
		if got := (&Mailer{hostname: in}).heloName(); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// timeoutError is what the net package returns for a read that ran out of time.
type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

func TestExplainDoesNotRepeatWhatItWasGiven(t *testing.T) {
	for in, want := range map[string]string{
		"dial tcp 10.1.2.3:587: connectex: No connection could be made because the target machine actively refused it.": "refused",
		"some other failure at 10.1.2.3:587": "see the Cause",
	} {
		got := explain(errors.New(in))
		if !strings.Contains(got, want) || strings.Contains(got, "10.1.2") {
			t.Errorf("%q -> %q", in, got)
		}
	}
	if got := explain(&net.DNSError{Err: "no such host", Name: "smtp.example.com"}); strings.Contains(got, "smtp.example.com") || !strings.Contains(got, "not found") {
		t.Errorf("%q", got)
	}
	if got := explain(&net.OpError{Op: "read", Net: "tcp", Err: timeoutError{}}); got != "timed out" {
		t.Errorf("%q", got)
	}
	if got := (&Error{Phase: "to", Code: 550, Enhanced: "5.1.1"}).Error(); got != "smtp to failed: the server answered 550 5.1.1" {
		t.Errorf("%q", got)
	}
}
