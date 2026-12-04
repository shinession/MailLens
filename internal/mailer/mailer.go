// Package mailer sends one plain text mail through an SMTP server. It uses the standard library only (net/smtp, crypto/tls,
// net/mail, mime) and is what the notice of unread mail (internal/hook) sends with: the one place where this program puts mail
// text on a network (AGENTS.md section 2).
//
// What it will not do: send a password over a connection that is not encrypted (with one exception that the owner decided on:
// a server on the owner's own network that has no encryption, set up with the security "none" and a login; the password then
// goes in clear text, but only to an address that is this computer or on a private network, judged by the address that the
// connection really has and not by the name in the settings), put anything but its own fixed words into a header (a header
// value with a line break is refused, so the text of a mail cannot add a header), or put the address of a person into an error
// text (the reply of a server often repeats the address it refused, so an error carries the code and the phase and nothing of
// the reply).
package mailer

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Settings is the server and the account that mail is sent through. Security is "starttls", "tls" or "none", as in the
// configuration (config.SMTP). With "none" nothing on the connection is encrypted: a login is then sent in clear text, and
// only to a server on this computer or on a private network.
type Settings struct {
	Host     string
	Port     int
	Security string
	User     string
	Password string
	From     string
}

// Mailer sends mail with its settings. It keeps no connection: every Send opens one and closes it.
type Mailer struct {
	set Settings

	// what the tests set
	tlsConfig *tls.Config
	timeout   time.Duration
	hostname  string
	now       func() time.Time
	dial      func(ctx context.Context, network, address string) (net.Conn, error) // nil: the network
}

// New returns a Mailer. The settings are not checked here: config.CheckUnreadNotify does that when the program starts.
func New(s Settings) *Mailer {
	return &Mailer{set: s, timeout: time.Minute, now: time.Now}
}

// Error is a failed send. It names the phase of the conversation that failed and, for an answer of the server, its code, and
// nothing of the text of the answer. Cause is for errors.Is and errors.As and is not in the text of the error.
type Error struct {
	Phase    string // connect, tls, hello, auth, from, to, data
	Code     int    // the reply code of the server, 0 when the failure was not an answer of the server
	Enhanced string // the enhanced status code of the answer such as 5.1.1, when it has one
	Hint     string
	Cause    error
}

func (e *Error) Error() string {
	var b strings.Builder
	b.WriteString("smtp " + e.Phase + " failed")
	if e.Code != 0 {
		b.WriteString(": the server answered " + strconv.Itoa(e.Code))
		if e.Enhanced != "" {
			b.WriteString(" " + e.Enhanced)
		}
	}
	if e.Hint != "" {
		b.WriteString(": " + e.Hint)
	}
	return b.String()
}

func (e *Error) Unwrap() error { return e.Cause }

// ServerTrouble says that the send failed because of the server or the settings and not because of this mail: nobody
// answered, the connection could not be made secure, the login or an address was refused, or the server gave a temporary
// answer. The same mail may be taken later, or once the settings are put right, so a caller that counts the tries of a mail
// does not count this one. Only a permanent refusal of the text itself (a 5xx answer to the data) says that the mail is the
// problem. A phase that is not known is not called trouble of the server either: it is the mail's.
func (e *Error) ServerTrouble() bool {
	switch e.Phase {
	case "connect", "tls", "hello", "auth", "from", "to":
		return true
	case "data":
		return e.Code < 500 || e.Code > 599 // no answer (the connection broke) or a temporary one
	}
	return false
}

// LoginRefused says that the server permanently refused the login (a 5xx answer to it). The same user and password can only
// be refused again, and some servers lock an account, or block an address, after a few wrong logins, so a caller that retries
// should wait long between tries.
func (e *Error) LoginRefused() bool { return e.Phase == "auth" && e.Code >= 500 && e.Code <= 599 }

var enhancedRe = regexp.MustCompile(`^([245]\.\d{1,3}\.\d{1,3})(\s|$)`)

// fail makes the Error of a phase from what the library returned.
func fail(phase string, err error) *Error {
	e := &Error{Phase: phase, Cause: err}
	var tp *textproto.Error
	if errors.As(err, &tp) {
		e.Code = tp.Code
		if m := enhancedRe.FindStringSubmatch(tp.Msg); m != nil {
			e.Enhanced = m[1]
		}
		return e
	}
	e.Hint = explain(err)
	return e
}

// explain says in words what kind of failure a network or certificate error is. The text of such an error holds the address
// that was dialled, so it is not repeated.
func explain(err error) string {
	var (
		unknown  x509.UnknownAuthorityError
		hostname x509.HostnameError
		invalid  x509.CertificateInvalidError
		record   tls.RecordHeaderError
		dns      *net.DNSError
		netErr   net.Error
	)
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.As(err, &unknown):
		return "the certificate of the server is not trusted"
	case errors.As(err, &hostname):
		return "the certificate of the server is for another host name than smtp.host"
	case errors.As(err, &invalid):
		return "the certificate of the server is not valid (expired?)"
	case errors.As(err, &record):
		return "the server does not speak TLS on this port (check smtp.port and smtp.security)"
	case errors.As(err, &dns):
		return "the host name of smtp.host was not found"
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()):
		return "timed out"
	case strings.Contains(err.Error(), "refused"):
		return "the connection was refused (check smtp.host and smtp.port)"
	case strings.Contains(err.Error(), "unencrypted connection"):
		return "the connection is not encrypted, so the password was not sent (with smtp.security \"none\" a password only goes to a server on this computer or on a private network)"
	}
	return "see the Cause of the error for more"
}

// Send sends a plain text mail from the address of the settings to one address. subject and body are text (UTF-8); the
// subject may not hold a line break. It returns an *Error when the server does not take the mail.
func (m *Mailer) Send(ctx context.Context, to, subject, body string) error {
	err := m.send(ctx, to, subject, body)
	var e *Error
	if err != nil && ctx.Err() != nil && errors.As(err, &e) && e.Code == 0 {
		e.Hint, e.Cause = "cancelled", ctx.Err() // the connection was closed because the context ended: that is the reason
	}
	return err
}

func (m *Mailer) send(ctx context.Context, to, subject, body string) error {
	from, rcpt, data, err := m.message(to, subject, body)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(m.timeout) // the real clock: m.now only dates the mail
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}

	dial := m.dial
	if dial == nil {
		dialer := net.Dialer{Deadline: deadline}
		dial = dialer.DialContext
	}
	raw, err := dial(ctx, "tcp", net.JoinHostPort(m.set.Host, strconv.Itoa(m.set.Port)))
	if err != nil {
		return fail("connect", err)
	}
	_ = raw.SetDeadline(deadline)
	finished := make(chan struct{})
	defer close(finished)
	go func() { // a cancelled context ends a conversation that waits for the server
		select {
		case <-ctx.Done():
			_ = raw.Close()
		case <-finished:
		}
	}()

	conn := net.Conn(raw)
	if m.set.Security == "tls" {
		tc := tls.Client(raw, m.tls())
		if err := tc.HandshakeContext(ctx); err != nil {
			_ = raw.Close()
			return fail("tls", err)
		}
		conn = tc
	}
	c, err := smtp.NewClient(conn, m.set.Host)
	if err != nil {
		_ = raw.Close()
		return fail("connect", err)
	}
	defer c.Close()
	if err := c.Hello(m.heloName()); err != nil {
		return fail("hello", err)
	}
	if m.set.Security == "starttls" {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return &Error{Phase: "tls", Hint: "the server does not offer STARTTLS (check smtp.security: \"none\" is for a server on your own network that has no encryption, \"tls\" for a port that is encrypted from the first byte)"}
		}
		if err := c.StartTLS(m.tls()); err != nil {
			return fail("tls", err)
		}
	}
	if m.set.User != "" {
		// Nothing is encrypted with the security "none": the password may then go in clear text to a server on this computer or
		// on a private network, and to no other. The address that the connection has decides, not the name in the settings,
		// which can point anywhere.
		a, err := m.auth(c, m.set.Security == "none" && remoteOnOwnNetwork(raw.RemoteAddr()))
		if err != nil {
			return err
		}
		if err := c.Auth(a); err != nil {
			return fail("auth", err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fail("from", err)
	}
	if err := c.Rcpt(rcpt); err != nil {
		return fail("to", err)
	}
	w, err := c.Data()
	if err != nil {
		return fail("data", err)
	}
	if _, err := w.Write(data); err != nil {
		_ = w.Close()
		return fail("data", err)
	}
	if err := w.Close(); err != nil {
		return fail("data", err)
	}
	_ = c.Quit() // the mail is accepted: a server that hangs up without a goodbye is no failure
	return nil
}

func (m *Mailer) tls() *tls.Config {
	var cfg *tls.Config
	if m.tlsConfig != nil {
		cfg = m.tlsConfig.Clone()
	} else {
		cfg = &tls.Config{}
	}
	if cfg.ServerName == "" {
		cfg.ServerName = m.set.Host
	}
	if cfg.MinVersion == 0 {
		cfg.MinVersion = tls.VersionTLS12
	}
	return cfg
}

// heloName is the name the program gives itself to the server: the name of this computer, in the characters of a host name.
func (m *Mailer) heloName() string {
	name := m.hostname
	if name == "" {
		name, _ = os.Hostname()
	}
	name = strings.Map(func(r rune) rune {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-') {
			return r
		}
		return '-'
	}, name)
	if strings.Trim(name, "-.") == "" {
		return "localhost"
	}
	return name
}

// auth picks the way of logging in that the server offers and the program can do: PLAIN, then LOGIN. A password only goes
// over an encrypted connection; the one exception is clearOK, which the caller sets when nothing is encrypted and the server
// is on this computer or on a private network (see onOwnNetwork). Both ways refuse otherwise, before anything is sent.
func (m *Mailer) auth(c *smtp.Client, clearOK bool) (smtp.Auth, error) {
	ok, offered := c.Extension("AUTH")
	if !ok {
		return nil, &Error{Phase: "auth", Hint: "the server does not offer a login (check smtp.user)"}
	}
	mechs := strings.Fields(strings.ToUpper(offered))
	for _, mech := range mechs {
		if mech == "PLAIN" {
			return &plainAuth{user: m.set.User, pass: m.set.Password, clearOK: clearOK}, nil
		}
	}
	for _, mech := range mechs {
		if mech == "LOGIN" {
			return &loginAuth{user: m.set.User, pass: m.set.Password, clearOK: clearOK}, nil
		}
	}
	return nil, &Error{Phase: "auth", Hint: "the server offers no login that this program can do (it offers: " + strings.Join(mechs, " ") + "; it can do PLAIN and LOGIN)"}
}

// refuseClear says whether a login must not start: the connection is not encrypted (smtp.ServerInfo.TLS is what the standard
// library knows about it) and the caller has not said that the server is on this computer or on a private network.
func refuseClear(server *smtp.ServerInfo, clearOK bool) bool { return !server.TLS && !clearOK }

// plainAuth is the PLAIN way of logging in (RFC 4616), as smtp.PlainAuth does it, except that it is the caller who decides
// whether a connection that is not encrypted may carry the password (the standard library only allows this computer by name).
type plainAuth struct {
	user, pass string
	clearOK    bool
}

func (a *plainAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if refuseClear(server, a.clearOK) {
		return "", nil, errors.New("unencrypted connection")
	}
	return "PLAIN", []byte("\x00" + a.user + "\x00" + a.pass), nil
}

func (a *plainAuth) Next(_ []byte, more bool) ([]byte, error) {
	if more {
		return nil, errors.New("unexpected challenge of the server")
	}
	return nil, nil
}

// loginAuth is the LOGIN way of logging in, which the standard library does not have and some servers (older Exchange
// among them) offer besides, or instead of, PLAIN.
type loginAuth struct {
	user, pass string
	clearOK    bool
}

// Start refuses to go on over a connection that is not encrypted unless the caller has allowed it (see plainAuth).
func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if refuseClear(server, a.clearOK) {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(challenge []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	switch c := strings.ToLower(string(challenge)); {
	case strings.Contains(c, "user"):
		return []byte(a.user), nil
	case strings.Contains(c, "pass"):
		return []byte(a.pass), nil
	}
	return nil, errors.New("unexpected challenge of the server")
}

// sharedAddressSpace is 100.64.0.0/10 (RFC 6598), which carriers and VPNs use inside their own networks; it is not routed on
// the internet.
var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

// onOwnNetwork says whether an address is this computer or a computer on a private network: loopback, private (RFC 1918 and
// the unique local addresses of IPv6), link local, or the shared address space of 100.64.0.0/10. A password in clear text is
// sent to such an address only. An IPv4 address written as IPv6 (::ffff:10.0.0.1) counts as the IPv4 address.
func onOwnNetwork(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || sharedAddressSpace.Contains(ip)
}

// remoteOnOwnNetwork asks the same of the address that a connection really has. Anything that is not a TCP address of this
// kind (there is none when the connection comes from the network) is not on the own network.
func remoteOnOwnNetwork(addr net.Addr) bool {
	ta, ok := addr.(*net.TCPAddr)
	if !ok {
		return false
	}
	ip, ok := netip.AddrFromSlice(ta.IP)
	return ok && onOwnNetwork(ip)
}

// message builds the mail: the headers, then the text in base64. The only text that goes into a header is the subject, as an
// encoded word when it is not plain ASCII, and the two addresses; a line break in any of them is refused.
func (m *Mailer) message(to, subject, body string) (from, rcpt string, data []byte, err error) {
	for _, h := range []string{m.set.From, to, subject} {
		if strings.ContainsAny(h, "\r\n") {
			return "", "", nil, errors.New("mailer: a header value must not hold a line break")
		}
	}
	fa, err := mail.ParseAddress(m.set.From)
	if err != nil {
		return "", "", nil, errors.New("mailer: the sender address is not an address")
	}
	ta, err := mail.ParseAddress(to)
	if err != nil {
		return "", "", nil, errors.New("mailer: the recipient address is not an address")
	}
	domain := "localhost"
	if _, d, ok := strings.Cut(fa.Address, "@"); ok && d != "" {
		domain = d
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", "", nil, err
	}

	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\r\n", args...) }
	line("From: %s", (&mail.Address{Name: "MailLens", Address: fa.Address}).String())
	line("To: %s", (&mail.Address{Address: ta.Address}).String())
	line("Subject: %s", encodeSubject(subject))
	line("Date: %s", m.now().Format(time.RFC1123Z))
	line("Message-ID: <%s@%s>", hex.EncodeToString(id[:]), domain)
	line("MIME-Version: 1.0")
	line("Content-Type: text/plain; charset=UTF-8")
	line("Content-Transfer-Encoding: base64")
	line("Auto-Submitted: auto-generated") // so that nothing answers it by itself
	line("X-MailLens-Notice: unread")
	b.WriteString("\r\n")
	enc := base64.StdEncoding.EncodeToString([]byte(body))
	for len(enc) > 76 {
		b.WriteString(enc[:76] + "\r\n")
		enc = enc[76:]
	}
	b.WriteString(enc + "\r\n")
	return fa.Address, ta.Address, []byte(b.String()), nil
}

// encodeSubject writes a subject as a header value: as it is when it is plain ASCII, otherwise as encoded words (RFC 2047).
func encodeSubject(s string) string { return mime.QEncoding.Encode("utf-8", s) }
