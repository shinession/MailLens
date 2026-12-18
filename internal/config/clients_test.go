package config

import (
	"strings"
	"testing"
)

func TestTheClientsSection(t *testing.T) {
	c := Clients{Enabled: true, Allowed: []string{" ab12c34 ", "JANE01"}, SchemaPrefix: "ml_"}
	for ee, want := range map[string]bool{"AB12C34": true, "jane01": true, " Jane01 ": true, "BOB01": false, "": false} {
		if got := c.Allows(ee); got != want {
			t.Errorf("Allows(%q) = %v", ee, got)
		}
	}
	if c.Allows("JANE01") != true || (Clients{Allowed: []string{"JANE01"}}).Allows("JANE01") {
		t.Error("a list that is off still allows")
	}
	for ee, want := range map[string]string{"AB12C34": "ml_ab12c34", " Jane01 ": "ml_jane01", "a-b": "", "x y": "", "": "", strings.Repeat("a", 41): ""} {
		if got := c.SchemaOf(ee); got != want {
			t.Errorf("SchemaOf(%q) = %q", ee, got)
		}
	}

	base := func() Config {
		cfg := Default()
		cfg.Auth.Enabled = true
		cfg.Clients.Enabled, cfg.Clients.Allowed = true, []string{"JANE01"}
		return cfg
	}
	if cfg := base(); cfg.validateClients() != nil {
		t.Errorf("a good section: %v", cfg.validateClients())
	}
	for name, change := range map[string]func(*Config){
		"without the sign-in":        func(c *Config) { c.Auth.Enabled = false },
		"nobody allowed":             func(c *Config) { c.Clients.Allowed = nil },
		"an allowed that is no code": func(c *Config) { c.Clients.Allowed = []string{"jane 01"} },
		"the page's own schema":      func(c *Config) { c.Postgres.Schema = "ml_jane01" },
		"no upload":                  func(c *Config) { c.Clients.MaxUploadMB = 0 },
		"no token days":              func(c *Config) { c.Clients.TokenDays = 0 },
		"a prefix in upper case":     func(c *Config) { c.Clients.SchemaPrefix = "ML_" },
		"a prefix that is long":      func(c *Config) { c.Clients.SchemaPrefix = strings.Repeat("a", 22) },
	} {
		cfg := base()
		change(&cfg)
		if err := cfg.validateClients(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// off: the list does not matter, the numbers still do
	cfg := Default()
	if err := cfg.validateClients(); err != nil {
		t.Errorf("the default: %v", err)
	}
	cfg.Clients.TokenDays = 0
	if cfg.validateClients() == nil {
		t.Error("a section that is off with a bad number")
	}
}

func TestTheClientsSectionFromAFile(t *testing.T) {
	cfg, err := parse([]byte(`{"auth": {"enabled": true, "owner_email": "o@example.com", "dash_api_url": "http://dash/api", "dash_api_salt": "s",
		"users": {"host": "db", "user": "reader"}}, "clients": {"enabled": true, "allowed": ["JANE01"], "attachments_dir": "clients"}}`), `C:\maillens\config\maillens.json`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Clients.AttachmentsDir != `C:\maillens\clients` || cfg.Clients.MaxUploadMB != 100 || cfg.Clients.TokenDays != 90 || cfg.Clients.SchemaPrefix != "ml_" {
		t.Errorf("the section: %+v", cfg.Clients)
	}
	if len(cfg.Unknown) != 0 {
		t.Errorf("unknown keys: %v", cfg.Unknown)
	}
}

func TestTheNoticesOfTheClientsAreOnByDefaultAndNeedACompleteMailServer(t *testing.T) {
	if !Default().Clients.Notices {
		t.Error("clients.notices is off by default")
	}
	cfg, err := parse([]byte(`{"auth": {"enabled": true, "owner_email": "o@example.com", "dash_api_url": "http://dash/api", "dash_api_salt": "s",
		"users": {"host": "db", "user": "reader"}}, "clients": {"enabled": true, "allowed": ["JANE01"], "notices": false}}`), `C:\maillens\config\maillens.json`)
	if err != nil || cfg.Clients.Notices || len(cfg.Unknown) != 0 {
		t.Fatalf("off in the file: %+v %v %v", cfg.Clients, err, cfg.Unknown)
	}
	// the page sends the notices of its clients only through a complete smtp section (SMTP.Check)
	s := SMTP{Host: "mail.example.com", Port: 25, Security: SecurityNone, From: "maillens@example.com"}
	if err := s.Check(); err != nil {
		t.Errorf("a complete section: %v", err)
	}
	for name, spoil := range map[string]func(*SMTP){
		"no host":       func(s *SMTP) { s.Host = "" },
		"a port twice":  func(s *SMTP) { s.Host = "mail.example.com:25" },
		"no from":       func(s *SMTP) { s.From = "" },
		"a user alone":  func(s *SMTP) { s.User = "u" },
		"bad security":  func(s *SMTP) { s.Security = "ssl" },
		"port too high": func(s *SMTP) { s.Port = 70000 },
	} {
		c := s
		spoil(&c)
		if c.Check() == nil {
			t.Errorf("%s: no error", name)
		}
	}
	// the default section (no host) is not complete: a page without one offers no notices
	if Default().SMTP.Check() == nil {
		t.Error("the default smtp section passed")
	}
}
