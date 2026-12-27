package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// DefaultPhotoURLTemplate is where the Dash application keeps the pictures of the employees, below the same host.
const DefaultPhotoURLTemplate = "/api/static/hr/{ee_code}.webp"

// Auth is the sign-in of the page. With Enabled false the page has no sign-in and only listens on the loopback
// interface. With Enabled true it can be opened to other computers: nobody sees anything without signing in, the owner
// of the mailbox sees all mail and everybody else only the mail they are part of (sender, To, Cc or Bcc).
//
// Everything is in the configuration file, secrets included: the file is not tracked by git and is never copied into a
// package.
type Auth struct {
	Enabled bool `json:"enabled"`
	// OwnerEmail is the e-mail address of the mailbox the index holds. The signed-in person whose address in the user
	// table is this one is the administrator and sees everything.
	OwnerEmail string `json:"owner_email"`
	// SessionHours is how long an idle sign-in stays valid; every request starts the time again.
	SessionHours int `json:"session_hours"`
	// PasswordLogin lets the login page ask for an account and a password, which the Dash application checks.
	PasswordLogin bool `json:"password_login"`
	// DashAPIURL is the root of the API of the Dash application including /api. It is used to check a password and to find
	// the person behind an employee code. DashAPIKey is the program key of MailLens there, a key of a permission group that is
	// granted the route user (since version 0.5.0 of the API). Without a key the requests are signed with DashAPISalt, the
	// api.salt_3 of the Dash application.
	DashAPIURL  string `json:"dash_api_url"`
	DashAPIKey  string `json:"dash_api_key"`
	DashAPISalt string `json:"dash_api_salt"`
	// SSOServer is the host of the Windows single sign-on service, SSOKey the key of MailLens there. Without SSOServer the
	// page offers no Windows sign-in.
	SSOServer string `json:"sso_server"`
	SSOKey    string `json:"sso_key"`
	// SSORequireSameIP refuses a Windows sign-in whose result was recorded for another address than the one that started
	// it. It is what stops a sign-in being forced on somebody else.
	SSORequireSameIP bool `json:"sso_require_same_ip"`
	// Users is the database and the table of the accounts of the Dash application.
	Users Users `json:"users"`
	// Redis keeps the sessions, the pending Windows sign-ins and the limits of failed sign-ins. Without Host they are
	// kept in the memory of this process: a restart ends the sessions, and only one process can serve the page.
	Redis Redis `json:"redis"`
}

// Users is where the accounts are: the table T_USER_ALL of the Dash application, read only. The program never writes to
// it and never reads its password column. Schema may be empty (the search path of the connection decides).
type Users struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
	SSLMode  string `json:"sslmode"`
	Schema   string `json:"schema"`
	Table    string `json:"table"`
}

// Redis holds the connection settings of the Redis server.
type Redis struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	DB       int    `json:"db"`
	Password string `json:"password"`
}

// Addr is host:port of the Redis server.
func (r Redis) Addr() string { return net.JoinHostPort(r.Host, strconv.Itoa(r.Port)) }

// DSN returns the whole target of the account database as ONE connection string (see Postgres.DSN).
func (u Users) DSN() string {
	return Postgres{Host: u.Host, Port: u.Port, Database: u.Database, User: u.User, Password: u.Password, SSLMode: u.SSLMode}.DSN()
}

var (
	// tableIdentRe is an identifier of the account table or its schema. The Dash application names its table in upper
	// case, so upper case is allowed here; the name is always quoted in a statement.
	tableIdentRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	baseSafeRe   = regexp.MustCompile(`^[A-Za-z0-9._~/-]+$`)
)

// normalizeWebAndAuth tidies the settings people type: the base path gets its slash, the e-mail address and the host
// names lose their case and their spaces.
func (c *Config) normalizeWebAndAuth() {
	c.Web.BasePath = normalizeBasePath(c.Web.BasePath)
	for i, h := range c.Web.AllowedHosts {
		c.Web.AllowedHosts[i] = strings.ToLower(strings.TrimSpace(h))
	}
	for i, p := range c.Web.TrustedProxies {
		c.Web.TrustedProxies[i] = strings.TrimSpace(p)
	}
	c.Web.PhotoURLTemplate = strings.TrimSpace(c.Web.PhotoURLTemplate)
	o := &c.Web.OfficeOpen
	o.Mode = strings.ToLower(strings.TrimSpace(o.Mode))
	for _, list := range []*[]string{&o.Excel, &o.Word, &o.PowerPoint} {
		for i, e := range *list {
			(*list)[i] = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e), "."))
		}
	}
	a := &c.Auth
	a.OwnerEmail = strings.ToLower(strings.TrimSpace(a.OwnerEmail))
	a.DashAPIURL = strings.TrimSpace(a.DashAPIURL)
	a.SSOServer = strings.TrimSpace(a.SSOServer)
	a.SSOKey = strings.TrimSpace(a.SSOKey)
	a.Users.Host = strings.TrimSpace(a.Users.Host)
	a.Users.Schema = strings.TrimSpace(a.Users.Schema)
	a.Users.Table = strings.TrimSpace(a.Users.Table)
	a.Redis.Host = strings.TrimSpace(a.Redis.Host)
}

// normalizeBasePath gives a path prefix its leading slash and takes its trailing one: "maillens/" is "/maillens".
func normalizeBasePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return strings.TrimRight(p, "/")
}

func (c *Config) validateWeb() error {
	w := c.Web
	if w.PageSize < 1 || w.PageSize > 200 {
		return errors.New("web.page_size must be between 1 and 200")
	}
	if c.Auth.Enabled {
		if err := checkListen(w.Listen); err != nil {
			return fmt.Errorf("web.listen: %w", err)
		}
	} else if err := checkLoopback(w.Listen); err != nil {
		return fmt.Errorf("web.listen: %w", err)
	}
	if w.BasePath != "" {
		if w.BasePath != normalizeBasePath(w.BasePath) || !baseSafeRe.MatchString(w.BasePath) ||
			strings.Contains(w.BasePath, "//") || strings.Contains(w.BasePath, "..") {
			return fmt.Errorf("web.base_path %q must look like /maillens (letters, digits and - . _ ~ between slashes, no trailing slash)", w.BasePath)
		}
	}
	if _, err := w.ProxyPrefixes(); err != nil {
		return err
	}
	for _, h := range w.AllowedHosts {
		if h == "" || strings.ContainsAny(h, " /\\:@?#") && !strings.HasPrefix(h, "[") {
			return fmt.Errorf("web.allowed_hosts: %q is not a host name (no scheme, no port, no path)", h)
		}
	}
	if t := w.PhotoURLTemplate; t != "" {
		if !strings.HasPrefix(t, "/") || strings.HasPrefix(t, "//") || strings.Contains(t, `\`) || !strings.Contains(t, "{ee_code}") {
			return fmt.Errorf("web.photo_url_template %q must be an address below this host that contains {ee_code}, for example %s", t, DefaultPhotoURLTemplate)
		}
	}
	return w.OfficeOpen.validate()
}

var officeTypeRe = regexp.MustCompile(`^[a-z0-9]{1,10}$`)

// validate checks the opening of attachments in Office: the mode, and that every file type is written as a bare extension and
// is in one list only (a file cannot open in two programs).
func (o OfficeOpen) validate() error {
	if o.Mode != "ofv" && o.Mode != "ofe" {
		return fmt.Errorf("web.office_open.mode %q must be ofv (view) or ofe (edit)", o.Mode)
	}
	seen := map[string]string{}
	for app, list := range map[string][]string{"excel": o.Excel, "word": o.Word, "powerpoint": o.PowerPoint} {
		for _, e := range list {
			if !officeTypeRe.MatchString(e) {
				return fmt.Errorf("web.office_open.%s: %q must be a file type such as xlsx (letters and digits, no dot)", app, e)
			}
			if other, dup := seen[e]; dup {
				return fmt.Errorf("web.office_open: the file type %q is in %s and in %s: it can open in one program only", e, other, app)
			}
			seen[e] = app
		}
	}
	return nil
}

// ProxyPrefixes returns web.trusted_proxies as networks; an address alone is a network of one.
func (w Web) ProxyPrefixes() ([]netip.Prefix, error) {
	out := make([]netip.Prefix, 0, len(w.TrustedProxies))
	for _, s := range w.TrustedProxies {
		s = strings.TrimSpace(s)
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("web.trusted_proxies: %q is neither an address nor a network such as 10.0.0.0/8", s)
		}
		a = a.WithZone("").Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

func (c *Config) validateAuth() error {
	a := c.Auth
	if !a.Enabled {
		return nil
	}
	switch {
	case !validEmail(a.OwnerEmail):
		return errors.New("auth.owner_email must be the e-mail address of the mailbox owner, for example jane.doe@example.com")
	case a.SessionHours < 1 || a.SessionHours > 168:
		return errors.New("auth.session_hours must be between 1 and 168")
	case !a.PasswordLogin && a.SSOServer == "":
		return errors.New("auth.password_login is off and auth.sso_server is empty: nobody could sign in")
	}
	if u, err := url.Parse(a.DashAPIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("auth.dash_api_url must be the address of the API of the Dash application including /api, for example http://dash-server/api")
	}
	if strings.TrimSpace(a.DashAPIKey) == "" && strings.TrimSpace(a.DashAPISalt) == "" {
		return errors.New("auth.dash_api_key is empty: it is the program key of MailLens at the API of the Dash application (or auth.dash_api_salt, the api.salt_3 of the Dash application)")
	}
	if strings.ContainsFunc(strings.TrimSpace(a.DashAPIKey), func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("auth.dash_api_key has characters that no key has")
	}
	if a.SSOServer != "" && a.SSOKey == "" {
		return errors.New("auth.sso_key is empty: it is the key of MailLens at the Windows sign-on service, needed for the Windows sign-in")
	}
	u := a.Users
	switch {
	case u.Host == "":
		return errors.New("auth.users.host is empty: it is the PostgreSQL server that holds the accounts of the Dash application")
	case u.Port < 1 || u.Port > 65535:
		return fmt.Errorf("auth.users.port %d is out of range", u.Port)
	case strings.TrimSpace(u.Database) == "":
		return errors.New("auth.users.database is empty")
	case strings.TrimSpace(u.User) == "":
		return errors.New("auth.users.user is empty: use an account that may only read the table")
	case !tableIdentRe.MatchString(u.Table):
		return fmt.Errorf("auth.users.table %q must be letters, digits and underscores", u.Table)
	case u.Schema != "" && !tableIdentRe.MatchString(u.Schema):
		return fmt.Errorf("auth.users.schema %q must be letters, digits and underscores, or empty", u.Schema)
	}
	switch u.SSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return fmt.Errorf("auth.users.sslmode %q is not valid", u.SSLMode)
	}
	if r := a.Redis; r.Host != "" {
		if r.Port < 1 || r.Port > 65535 {
			return fmt.Errorf("auth.redis.port %d is out of range", r.Port)
		}
		if r.DB < 0 {
			return errors.New("auth.redis.db must not be negative")
		}
	}
	return nil
}

// validEmail is a plain check of an address as people write it into the settings: one @ with something on both sides
// and no spaces. It does not try to be the RFC.
func validEmail(s string) bool {
	if s == "" || strings.ContainsAny(s, " \t\r\n<>,;\"") || strings.Count(s, "@") != 1 {
		return false
	}
	local, domain, _ := strings.Cut(s, "@")
	return local != "" && domain != "" && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}
