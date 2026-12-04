// Package mailertest is a small SMTP server for tests. It takes the mail it is sent and keeps it, can be told to ask for
// TLS or a login, and can be told to refuse a recipient or the data, so that the code that sends mail is tried against a
// server that does what real ones do. It listens on the loopback address only and is not part of the program.
package mailertest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// Options say what the server is like.
type Options struct {
	// TLS is the certificate of the server; the server can do TLS only when it is set.
	TLS *tls.Config
	// Implicit starts TLS on the first byte, like port 465; StartTLS offers STARTTLS in the answer to EHLO, like port 587.
	Implicit bool
	StartTLS bool
	// Auth are the ways of logging in that the server offers ("PLAIN", "LOGIN"). Real servers offer them after TLS only;
	// AuthAlways offers them before, to try a client that must not send a password in the clear.
	Auth       []string
	AuthAlways bool
	// User and Pass are the account that a login must name; a server without them takes no login.
	User, Pass string
	// RejectRcpt and RejectData are the whole answer to RCPT TO and to the end of the data, for example
	// "550 5.1.1 <jane@example.com>: Recipient address rejected: User unknown".
	RejectRcpt, RejectData string
	// Silent accepts connections and never says a word.
	Silent bool
}

// Message is a mail that the server took.
type Message struct {
	From     string
	To       []string
	Data     string // as sent, with the dots of the lines unstuffed
	TLS      bool   // the conversation was encrypted when the mail came
	AuthUser string // who logged in, "" when nobody did
}

// Server is a running fake server.
type Server struct {
	Host string
	Port int

	o  Options
	ln net.Listener

	mu       sync.Mutex
	messages []Message
	conns    int
	authTLS  []bool
}

// New starts a server on a free port of the loopback interface. It stops when the test ends.
func New(t testing.TB, o Options) *Server {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, o: o, ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns++
			s.mu.Unlock()
			go s.serve(c)
		}
	}()
	return s
}

// Messages returns the mail that the server took.
func (s *Server) Messages() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Message(nil), s.messages...)
}

// Connections is how many connections were made.
func (s *Server) Connections() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns
}

// LoginsInTheClear is how many logins were tried while the conversation was not encrypted.
func (s *Server) LoginsInTheClear() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, tlsOn := range s.authTLS {
		if !tlsOn {
			n++
		}
	}
	return n
}

// SelfSigned makes a certificate for 127.0.0.1 and localhost: the configuration of the server, and a pool that trusts it for
// the client.
func SelfSigned(t testing.TB) (server *tls.Config, trust *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "maillens test"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, DNSNames: []string{"localhost"},
		BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}, MinVersion: tls.VersionTLS12}, pool
}

type session struct {
	s        *Server
	conn     net.Conn
	r        *bufio.Reader
	tlsOn    bool
	from     string
	rcpt     []string
	authUser string
}

func (s *Server) serve(c net.Conn) {
	defer c.Close()
	if s.o.Silent {
		_, _ = bufio.NewReader(c).ReadByte() // until the client gives up
		return
	}
	ss := &session{s: s, conn: c}
	if s.o.Implicit {
		tc := tls.Server(c, s.o.TLS)
		if err := tc.Handshake(); err != nil {
			return
		}
		ss.conn, ss.tlsOn = tc, true
	}
	ss.r = bufio.NewReader(ss.conn)
	ss.say("220 fake.example.com ESMTP ready")
	for {
		line, err := ss.r.ReadString('\n')
		if err != nil {
			return
		}
		if !ss.command(strings.TrimRight(line, "\r\n")) {
			return
		}
	}
}

func (ss *session) say(format string, args ...any) {
	_, _ = fmt.Fprintf(ss.conn, format+"\r\n", args...)
}

func (ss *session) offersAuth() bool {
	return len(ss.s.o.Auth) > 0 && (ss.tlsOn || ss.s.o.AuthAlways)
}

// command answers one line of the client and says whether the conversation goes on.
func (ss *session) command(line string) bool {
	verb, rest, _ := strings.Cut(line, " ")
	switch strings.ToUpper(verb) {
	case "EHLO", "HELO":
		ss.say("250-fake.example.com")
		ss.say("250-8BITMIME")
		if ss.s.o.StartTLS && !ss.tlsOn {
			ss.say("250-STARTTLS")
		}
		if ss.offersAuth() {
			ss.say("250-AUTH %s", strings.Join(ss.s.o.Auth, " "))
		}
		ss.say("250 OK")
	case "STARTTLS":
		if !ss.s.o.StartTLS || ss.tlsOn {
			ss.say("503 5.5.1 not now")
			return true
		}
		ss.say("220 2.0.0 ready to start TLS")
		tc := tls.Server(ss.conn, ss.s.o.TLS)
		if err := tc.Handshake(); err != nil {
			return false
		}
		ss.conn, ss.r, ss.tlsOn = tc, bufio.NewReader(tc), true
	case "AUTH":
		ss.auth(rest)
	case "MAIL":
		ss.from, ss.rcpt = angle(rest), nil
		ss.say("250 2.1.0 OK")
	case "RCPT":
		if r := ss.s.o.RejectRcpt; r != "" {
			ss.say("%s", r)
			return true
		}
		ss.rcpt = append(ss.rcpt, angle(rest))
		ss.say("250 2.1.5 OK")
	case "DATA":
		ss.data()
	case "RSET":
		ss.from, ss.rcpt = "", nil
		ss.say("250 2.0.0 OK")
	case "NOOP":
		ss.say("250 2.0.0 OK")
	case "QUIT":
		ss.say("221 2.0.0 bye")
		return false
	default:
		ss.say("502 5.5.2 command not recognised")
	}
	return true
}

// angle takes the address out of "FROM:<a@example.com> BODY=8BITMIME".
func angle(s string) string {
	i, j := strings.Index(s, "<"), strings.Index(s, ">")
	if i < 0 || j < i {
		return s
	}
	return s[i+1 : j]
}

func (ss *session) auth(rest string) {
	mech, initial, _ := strings.Cut(rest, " ")
	mech = strings.ToUpper(mech)
	ss.s.mu.Lock()
	ss.s.authTLS = append(ss.s.authTLS, ss.tlsOn)
	ss.s.mu.Unlock()
	if !ss.offersAuth() || ss.s.o.User == "" {
		ss.say("504 5.7.4 no login")
		return
	}
	read := func(prompt string) (string, bool) {
		ss.say("334 %s", base64.StdEncoding.EncodeToString([]byte(prompt)))
		line, err := ss.r.ReadString('\n')
		if err != nil {
			return "", false
		}
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(line))
		return string(b), err == nil
	}
	var user, pass string
	switch mech {
	case "PLAIN":
		if initial == "" {
			var ok bool
			if initial, ok = read(""); !ok {
				return
			}
		} else {
			b, err := base64.StdEncoding.DecodeString(initial)
			if err != nil {
				ss.say("501 5.5.2 bad encoding")
				return
			}
			initial = string(b)
		}
		parts := strings.Split(initial, "\x00") // identity, user, password
		if len(parts) != 3 {
			ss.say("501 5.5.2 bad response")
			return
		}
		user, pass = parts[1], parts[2]
	case "LOGIN":
		var ok bool
		if user, ok = read("Username:"); !ok {
			return
		}
		if pass, ok = read("Password:"); !ok {
			return
		}
	default:
		ss.say("504 5.5.4 unknown mechanism")
		return
	}
	if user != ss.s.o.User || pass != ss.s.o.Pass {
		ss.say("535 5.7.8 authentication failed for <%s>", user)
		return
	}
	ss.authUser = user
	ss.say("235 2.7.0 welcome")
}

func (ss *session) data() {
	if ss.from == "" || len(ss.rcpt) == 0 {
		ss.say("503 5.5.1 need MAIL and RCPT first")
		return
	}
	ss.say("354 end with a dot")
	var b strings.Builder
	for {
		line, err := ss.r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "." {
			break
		}
		line = strings.TrimPrefix(line, ".") // a line that began with a dot has it doubled
		b.WriteString(line + "\r\n")
	}
	if r := ss.s.o.RejectData; r != "" {
		ss.say("%s", r)
		return
	}
	ss.s.mu.Lock()
	ss.s.messages = append(ss.s.messages, Message{From: ss.from, To: ss.rcpt, Data: b.String(), TLS: ss.tlsOn, AuthUser: ss.authUser})
	ss.s.mu.Unlock()
	ss.from, ss.rcpt = "", nil
	ss.say("250 2.0.0 queued")
}
