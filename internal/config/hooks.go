package config

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
)

// SMTP is the mail server that the notice of unread mail is sent through (hooks.unread_notify). It is the only network
// connection of this program that carries mail text, and it is used for nothing else. The password is a secret like the
// others of the configuration file: the file is not tracked by git and is never copied into a package.
type SMTP struct {
	Host string `json:"host"`
	Port int    `json:"port"`
	// Security says how the connection is protected: "starttls" (it starts in clear text and is upgraded before anything
	// is sent: usually port 587), "tls" (encrypted from the first byte: usually port 465) or "none" (not encrypted: for a
	// mail server on your own network that has no encryption).
	Security string `json:"security"`
	// User and Password log in to the server. Both empty sends without logging in. A password goes over an encrypted
	// connection; with Security "none" it goes in clear text, and the mailer sends it only to an address that is this
	// computer or on a private network (it looks at the address it connected to, so a name that points to the internet is
	// refused when it is used, not when the settings are read).
	User     string `json:"user"`
	Password string `json:"password"`
	// From is the address the notice is sent from. Many servers insist that it is an address of the account that logs in.
	From string `json:"from"`
}

// Security values of SMTP.Security.
const (
	SecurityStartTLS = "starttls"
	SecurityTLS      = "tls"
	SecurityNone     = "none"
)

// Hooks are the things the program does by itself when something happens to the mail. Each has its own key; none does
// anything unless its Enabled is true.
type Hooks struct {
	UnreadNotify UnreadNotify `json:"unread_notify"`
}

// UnreadNotify tells the owner of the mailbox, in another mailbox, about the mail in the Inbox that has stayed unread: a
// notice that lists the sender, the time, the subject and the start of the text of each such mail. It is the only way mail
// text leaves this computer (AGENTS.md section 2): off unless Enabled, sent to To and nowhere else, never with an
// attachment, never for a message of a data file.
//
// A message is told about once, when it was received at least AfterMinutes ago (and at most MaxAgeMinutes ago: older
// mail is never told about, so that switching the notice on, or starting the computer after a weekend, does not send the
// backlog), and Outlook says right then that it is still unread.
type UnreadNotify struct {
	Enabled bool `json:"enabled"`
	// To is the address of the other mailbox.
	To           string `json:"to"`
	AfterMinutes int    `json:"after_minutes"`
	// MaxAgeMinutes is how old a mail may be and still be told about.
	MaxAgeMinutes int `json:"max_age_minutes"`
	// BodyChars is how many characters of the text of a mail the notice shows; 0 shows none of it.
	BodyChars int `json:"body_chars"`
}

// normalizeHooks tidies what people type: spaces around the host, the addresses and the security word. The password is
// left as it is, a space can belong to it.
func (c *Config) normalizeHooks() {
	s := &c.SMTP
	s.Host = strings.TrimSpace(s.Host)
	s.User = strings.TrimSpace(s.User)
	s.From = strings.TrimSpace(s.From)
	s.Security = strings.ToLower(strings.TrimSpace(s.Security))
	c.Hooks.UnreadNotify.To = strings.TrimSpace(c.Hooks.UnreadNotify.To)
}

// validateHooks checks the notice of unread mail when it is switched on; a section that is off is not looked at, so a
// half-filled one does not keep the program from starting.
func (c *Config) validateHooks() error {
	if !c.Hooks.UnreadNotify.Enabled {
		return nil
	}
	return c.CheckUnreadNotify()
}

// CheckUnreadNotify checks the settings of the notice of unread mail and of the mail server whether the notice is
// switched on or not ("maillens hook -test" uses it to try the settings before they are switched on).
func (c *Config) CheckUnreadNotify() error {
	n := c.Hooks.UnreadNotify
	switch {
	case !slices.Contains(c.Outlook.Stores, "mailbox"):
		return errors.New(`hooks.unread_notify tells about the Inbox of the primary mailbox: outlook.stores must include "mailbox"`)
	case !validEmail(n.To):
		return errors.New("hooks.unread_notify.to must be the e-mail address of the other mailbox, for example jane.doe@example.com")
	case n.AfterMinutes < 1 || n.AfterMinutes > 720:
		return errors.New("hooks.unread_notify.after_minutes must be between 1 and 720")
	case n.MaxAgeMinutes <= n.AfterMinutes || n.MaxAgeMinutes > 4320:
		return errors.New("hooks.unread_notify.max_age_minutes must be more than after_minutes and at most 4320 (three days)")
	case n.BodyChars < 0 || n.BodyChars > 2000:
		return errors.New("hooks.unread_notify.body_chars must be between 0 and 2000 (0 shows none of the text of a mail)")
	}
	return c.SMTP.Check()
}

// Check checks the settings of the mail server: a host without a port, a port, the address the mail comes from, one of the
// three kinds of security, and a user and a password together or neither. The page also uses it to say whether it can send
// the notices of its clients (clients.notices).
func (s SMTP) Check() error {
	switch {
	case s.Host == "":
		return errors.New("smtp.host is empty: it is the mail server that the notice is sent through")
	case strings.ContainsAny(s.Host, " \t/\\@?#") || (strings.Contains(s.Host, ":") && net.ParseIP(strings.Trim(s.Host, "[]")) == nil):
		return fmt.Errorf("smtp.host %q must be a host name or an address without a port (the port is smtp.port)", s.Host)
	case s.Port < 1 || s.Port > 65535:
		return fmt.Errorf("smtp.port %d is out of range", s.Port)
	case !validEmail(s.From):
		return errors.New("smtp.from must be the e-mail address the notice is sent from, for example maillens@example.com")
	}
	switch s.Security {
	case SecurityStartTLS, SecurityTLS, SecurityNone:
	default:
		return fmt.Errorf(`smtp.security %q must be "starttls", "tls" or "none"`, s.Security)
	}
	if (s.User == "") != (s.Password == "") {
		return errors.New("smtp.user and smtp.password go together: set both, or leave both empty")
	}
	return nil
}
