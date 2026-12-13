package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func parseHooks(t *testing.T, json string) (*Config, error) {
	t.Helper()
	return parse([]byte(json), filepath.Join(t.TempDir(), "config", "maillens.json"))
}

// valid is a notice that is switched on and complete.
const validNotice = `{
	"smtp": {"host": "smtp.example.com", "port": 587, "security": "starttls", "user": "maillens@example.com", "password": "pw", "from": "maillens@example.com"},
	"hooks": {"unread_notify": {"enabled": true, "to": "jane.doe@example.com"}}
}`

func TestTheNoticeOfUnreadMailIsOffAndHoldsTheAgreedNumbersByDefault(t *testing.T) {
	cfg, err := parseHooks(t, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	n := cfg.Hooks.UnreadNotify
	if n.Enabled || n.To != "" {
		t.Errorf("the notice sends mail text out of this computer: it is off and has no address until the file switches it on: %+v", n)
	}
	if n.AfterMinutes != 10 || n.MaxAgeMinutes != 60 || n.BodyChars != 300 {
		t.Errorf("10 minutes, 60 minutes at most, 300 characters of the text: %+v", n)
	}
	if s := cfg.SMTP; s.Port != 587 || s.Security != SecurityStartTLS || s.Host != "" || s.User != "" || s.Password != "" || s.From != "" {
		t.Errorf("starttls on port 587 and nothing else: %+v", s)
	}
	// a notice that is off is not looked at: half a section does not keep the program from starting
	if _, err := parseHooks(t, `{"smtp": {"host": "bad host/", "port": 0, "security": "x"}, "hooks": {"unread_notify": {"enabled": false, "to": "not an address", "after_minutes": 0}}}`); err != nil {
		t.Errorf("a notice that is off must not be checked: %v", err)
	}
}

func TestTheNoticeOfUnreadMailLoadsWhenItIsCompleteAndTidiesWhatPeopleType(t *testing.T) {
	cfg, err := parseHooks(t, validNotice)
	if err != nil {
		t.Fatal(err)
	}
	if n := cfg.Hooks.UnreadNotify; !n.Enabled || n.To != "jane.doe@example.com" || n.AfterMinutes != 10 {
		t.Errorf("%+v", n)
	}
	cfg, err = parseHooks(t, `{
		"smtp": {"host": "  smtp.example.com ", "port": 465, "security": " TLS ", "user": " u@example.com ", "password": " a b ", "from": " from@example.com "},
		"hooks": {"unread_notify": {"enabled": true, "to": " Jane.Doe@Example.com ", "after_minutes": 5, "max_age_minutes": 30, "body_chars": 0}}
	}`)
	if err != nil {
		t.Fatal(err)
	}
	s, n := cfg.SMTP, cfg.Hooks.UnreadNotify
	if s.Host != "smtp.example.com" || s.Security != SecurityTLS || s.User != "u@example.com" || s.From != "from@example.com" || n.To != "Jane.Doe@Example.com" {
		t.Errorf("spaces and the case of the security word are tidied: %+v %+v", s, n)
	}
	if s.Password != " a b " {
		t.Errorf("a space can belong to a password, it is left alone: %q", s.Password)
	}
	if n.BodyChars != 0 {
		t.Error("0 characters of the text is a valid choice, not a missing value")
	}
}

func TestTheNoticeOfUnreadMailIsCheckedWhenItIsSwitchedOn(t *testing.T) {
	for name, c := range map[string]struct{ json, want string }{
		"no address":                {`{"hooks": {"unread_notify": {"enabled": true}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "hooks.unread_notify.to"},
		"an address without @":      {`{"hooks": {"unread_notify": {"enabled": true, "to": "jane"}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "hooks.unread_notify.to"},
		"two addresses":             {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com,b@example.com"}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "hooks.unread_notify.to"},
		"no wait":                   {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com", "after_minutes": 0}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "after_minutes"},
		"a wait of more than 12h":   {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com", "after_minutes": 721, "max_age_minutes": 900}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "after_minutes"},
		"a window of nothing":       {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com", "after_minutes": 10, "max_age_minutes": 10}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "max_age_minutes"},
		"a window of a week":        {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com", "max_age_minutes": 10081}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "max_age_minutes"},
		"a negative text":           {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com", "body_chars": -1}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "body_chars"},
		"a long text":               {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com", "body_chars": 2001}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "body_chars"},
		"no mailbox among stores":   {`{"outlook": {"stores": ["pst"]}, "hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "h", "from": "a@example.com"}}`, "outlook.stores"},
		"no server":                 {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"from": "a@example.com"}}`, "smtp.host"},
		"a server with a port":      {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "mail.example.com:587", "from": "a@example.com"}}`, "smtp.host"},
		"a server with a path":      {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "mail.example.com/x", "from": "a@example.com"}}`, "smtp.host"},
		"a port of 0":               {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "h", "port": 0, "from": "a@example.com"}}`, "smtp.port"},
		"a port of 70000":           {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "h", "port": 70000, "from": "a@example.com"}}`, "smtp.port"},
		"no sender":                 {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "h"}}`, "smtp.from"},
		"a security that is none":   {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "h", "from": "a@example.com", "security": "ssl"}}`, "smtp.security"},
		"a user without a password": {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "h", "from": "a@example.com", "user": "u"}}`, "smtp.password"},
		"a password without a user": {`{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com"}}, "smtp": {"host": "h", "from": "a@example.com", "password": "p"}}`, "smtp.user"},
	} {
		_, err := parseHooks(t, c.json)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error that names %q, got %v", name, c.want, err)
		}
	}
}

func TestAServerThatAsksForNoPasswordCanBeUsedWithoutEncryption(t *testing.T) {
	for _, host := range []string{"relay.example.com", "10.1.2.3", "::1", "[::1]"} {
		_, err := parseHooks(t, `{"smtp": {"host": "`+host+`", "port": 25, "security": "none", "from": "maillens@example.com"}, "hooks": {"unread_notify": {"enabled": true, "to": "jane@example.com"}}}`)
		if err != nil {
			t.Errorf("an internal relay without a login: host %q: %v", host, err)
		}
	}
}

// A mail server on the owner's own network may have no encryption and ask for a login. The settings allow that (the security
// "none" with a user and a password); the mailer then sends the password only to a private address, which it can only know
// when it connects, so the settings do not refuse a name.
func TestALoginWithoutEncryptionIsAllowedForAServerOnTheOwnNetwork(t *testing.T) {
	for _, host := range []string{"10.20.30.40", "relay.corp.local", "mail.example.com", "::1"} {
		cfg, err := parseHooks(t, `{"smtp": {"host": "`+host+`", "port": 2525, "security": "none", "user": "u", "password": "p", "from": "maillens@example.com"}, "hooks": {"unread_notify": {"enabled": true, "to": "jane@example.com"}}}`)
		if err != nil {
			t.Errorf("host %q: %v", host, err)
			continue
		}
		if s := cfg.SMTP; s.Security != SecurityNone || s.User != "u" || s.Password != "p" || s.Port != 2525 {
			t.Errorf("%+v", s)
		}
	}
	// the pair still goes together, and a security word that is no word is still refused
	for _, bad := range []string{`"security": "none", "user": "u"`, `"security": "none", "password": "p"`, `"security": "plain", "user": "u", "password": "p"`} {
		if _, err := parseHooks(t, `{"smtp": {"host": "h", "from": "maillens@example.com", `+bad+`}, "hooks": {"unread_notify": {"enabled": true, "to": "jane@example.com"}}}`); err == nil {
			t.Errorf("%s must be refused", bad)
		}
	}
}

// "maillens hook -test" tries the settings before the notice is switched on, so the check can be asked for on its own.
func TestTheSettingsCanBeCheckedWhileTheNoticeIsOff(t *testing.T) {
	cfg, err := parseHooks(t, strings.Replace(validNotice, `"enabled": true`, `"enabled": false`, 1))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.CheckUnreadNotify(); err != nil {
		t.Errorf("complete settings of a notice that is off: %v", err)
	}
	cfg.Hooks.UnreadNotify.To = ""
	if err := cfg.CheckUnreadNotify(); err == nil || !strings.Contains(err.Error(), "hooks.unread_notify.to") {
		t.Errorf("without an address the settings are not complete: %v", err)
	}
}

func TestTheExampleFileHoldsTheNoticeSwitchedOffAndEmpty(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "maillens.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"smtp"`, `"security"`, `"from"`, `"hooks"`, `"unread_notify"`, `"after_minutes"`, `"max_age_minutes"`, `"body_chars"`, `"to"`} {
		if !strings.Contains(string(data), key) {
			t.Errorf("the example file does not show %s", key)
		}
	}
	cfg, err := parse(data, filepath.Join(t.TempDir(), "config", "maillens.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Hooks.UnreadNotify.Enabled || cfg.Hooks.UnreadNotify.To != "" || cfg.SMTP.Host != "" || cfg.SMTP.Password != "" {
		t.Errorf("the example must send nothing anywhere: %+v %+v", cfg.Hooks, cfg.SMTP)
	}
}

// A hook or a key of a newer version is listed, not refused: this version does not run what it does not know.
func TestUnknownKeysOfTheHooksAreListedNotRefused(t *testing.T) {
	cfg, err := parseHooks(t, `{"hooks": {"unread_notify": {"enabled": true, "to": "a@example.com", "also_to": "b@example.com"},
		"unread_forward": {"enabled": true}}, "smtp": {"host": "h", "from": "a@example.com", "hots": "x"}}`)
	if err != nil {
		t.Fatalf("unknown keys must not be refused: %v", err)
	}
	want := "hooks.unread_forward hooks.unread_notify.also_to smtp.hots"
	if got := strings.Join(cfg.Unknown, " "); got != want {
		t.Errorf("Unknown = %q, want %q", got, want)
	}
	if !cfg.Hooks.UnreadNotify.Enabled || cfg.Hooks.UnreadNotify.To != "a@example.com" || cfg.SMTP.Host != "h" {
		t.Errorf("the keys it knows still apply: %+v %+v", cfg.Hooks.UnreadNotify, cfg.SMTP)
	}
}
