package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Clients lets the people of the list sync their own mailbox into this database with the client of maillens
// (docs/client.md): a maillens.exe without a config file, on their own computer, that reads their Outlook and writes
// through the interface of this page, never straight into PostgreSQL. The page makes the schema of each person
// (SchemaPrefix and the employee code), registers the mailbox and keeps the attachments they upload in a folder of its
// own. It needs the sign-in (auth.enabled), as the client signs in like a browser does.
type Clients struct {
	Enabled bool `json:"enabled"`
	// Allowed are the employee codes that may sync a mailbox with the client. Nobody else may, whatever their account.
	Allowed []string `json:"allowed"`
	// AttachmentsDir is the folder that holds the attachments the clients upload: one folder per mailbox below it,
	// named after its schema. Empty: a client cannot keep its attachments on the server (only in a folder of its own, or
	// not at all). A relative folder is relative to the folder above config.
	AttachmentsDir string `json:"attachments_dir"`
	// MaxUploadMB is the largest attachment file a client may upload; a larger one is not saved (it is listed). It is
	// also the largest request of the interface, and the reverse proxy must let requests of this size through.
	MaxUploadMB int `json:"max_upload_mb"`
	// TokenDays is how long the sign-in of a client lasts without being used; it is renewed while the client syncs.
	TokenDays int `json:"token_days"`
	// SchemaPrefix and the employee code in lower case make the schema of a person's mailbox.
	SchemaPrefix string `json:"schema_prefix"`
	// Notices lets a client have its notice of unread mail sent by this page, through the mail server of smtp, so that the
	// person does not need settings of a mail server of their own (0.3.3). The page sends only notices that it writes
	// itself from the index of the client's mailbox, to the address the client names, at most hook.MaxNoticesPerHour an
	// hour. It needs a complete smtp section; without one a client can only send its notices itself.
	Notices bool `json:"notices"`
}

var eeRe = regexp.MustCompile(`^[A-Za-z0-9]{1,40}$`)

// ValidEE reports whether a text can be an employee code in the name of a schema.
func ValidEE(ee string) bool { return eeRe.MatchString(strings.TrimSpace(ee)) }

// Allows says whether the employee code may sync a mailbox with the client.
func (c Clients) Allows(ee string) bool {
	ee = strings.TrimSpace(ee)
	return c.Enabled && ee != "" && slices.ContainsFunc(c.Allowed, func(a string) bool { return strings.EqualFold(strings.TrimSpace(a), ee) })
}

// SchemaOf is the schema of the mailbox of an employee code, or "" for a code that cannot name one.
func (c Clients) SchemaOf(ee string) string {
	ee = strings.TrimSpace(ee)
	if !ValidEE(ee) {
		return ""
	}
	s := c.SchemaPrefix + strings.ToLower(ee)
	if !identRe.MatchString(s) {
		return ""
	}
	return s
}

func (c *Config) normalizeClients() {
	cl := &c.Clients
	if d := strings.TrimSpace(cl.AttachmentsDir); d != "" && !filepath.IsAbs(d) {
		cl.AttachmentsDir = filepath.Join(c.BaseDir, d)
	} else {
		cl.AttachmentsDir = d
	}
	cl.SchemaPrefix = strings.TrimSpace(cl.SchemaPrefix)
}

func (c *Config) validateClients() error {
	cl := c.Clients
	switch {
	case cl.MaxUploadMB < 1 || cl.MaxUploadMB > 2048:
		return fmt.Errorf("clients.max_upload_mb %d must be between 1 and 2048", cl.MaxUploadMB)
	case cl.TokenDays < 1 || cl.TokenDays > 3650:
		return fmt.Errorf("clients.token_days %d must be between 1 and 3650", cl.TokenDays)
	case !regexp.MustCompile(`^[a-z_][a-z0-9_]{0,20}$`).MatchString(cl.SchemaPrefix):
		return fmt.Errorf("clients.schema_prefix %q must be lower case letters, digits and underscores (at most 21), starting with a letter or underscore", cl.SchemaPrefix)
	}
	if !cl.Enabled {
		return nil
	}
	if !c.Auth.Enabled {
		return errors.New("clients.enabled needs auth.enabled: a client signs in like a browser")
	}
	if len(cl.Allowed) == 0 {
		return errors.New("clients.allowed is empty: list the employee codes that may sync a mailbox with the client")
	}
	for _, ee := range cl.Allowed {
		if !ValidEE(ee) {
			return fmt.Errorf("clients.allowed: %q is not an employee code", ee)
		}
		if s := cl.SchemaOf(ee); s == c.Postgres.Schema {
			return fmt.Errorf("clients.allowed: the schema of %s would be %s, the schema of this page's own mailbox", ee, s)
		}
	}
	return nil
}
