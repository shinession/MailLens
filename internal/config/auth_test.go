package config

import (
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// enabledConfig is a configuration with the sign-in switched on, the way a deployment fills it in.
func enabledConfig() Config {
	c := Default()
	c.Web.Listen = "0.0.0.0:8765"
	a := &c.Auth
	a.Enabled = true
	a.OwnerEmail = "owner@example.com"
	a.DashAPIURL = "http://dash.example.com/api"
	a.DashAPISalt = "salt-three"
	a.SSOServer = "sso.example.com"
	a.SSOKey = "sso_the-key-of-maillens"
	a.Users.Host, a.Users.User, a.Users.Password = "db.example.com", "reader", "pw"
	return c
}

func TestTheSignInIsOffByDefaultAndTheDefaultsAreValid(t *testing.T) {
	d := Default()
	if d.Auth.Enabled {
		t.Fatal("the page has no sign-in unless somebody switches it on")
	}
	if d.Auth.SessionHours != 24 || !d.Auth.PasswordLogin || !d.Auth.SSORequireSameIP {
		t.Errorf("auth defaults: %+v", d.Auth)
	}
	if d.Auth.Users.Database != "Auth" || d.Auth.Users.Table != "T_USER_ALL" || d.Auth.Users.Port != 5432 {
		t.Errorf("users defaults: %+v", d.Auth.Users)
	}
	if d.Auth.Redis.Host != "" || d.Auth.Redis.Port != 6379 {
		t.Errorf("redis defaults: %+v", d.Auth.Redis)
	}
	if d.Web.PhotoURLTemplate != DefaultPhotoURLTemplate || d.Web.BasePath != "" {
		t.Errorf("web defaults: %+v", d.Web)
	}
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAnOpenListenAddressNeedsTheSignIn(t *testing.T) {
	c := Default()
	c.Web.Listen = "0.0.0.0:8765"
	if err := c.Validate(); err == nil || !strings.Contains(err.Error(), "auth.enabled") {
		t.Errorf("without the sign-in a public address is refused, and the error says what to do: %v", err)
	}
	e := enabledConfig()
	if err := e.Validate(); err != nil {
		t.Fatalf("a complete configuration with the sign-in must be valid: %v", err)
	}
	for _, l := range []string{"0.0.0.0:8765", "192.168.1.5:80", "[::]:8765", ":8765", "127.0.0.1:8765"} {
		e.Web.Listen = l
		if err := e.Validate(); err != nil {
			t.Errorf("%s with the sign-in: %v", l, err)
		}
	}
	for _, l := range []string{"0.0.0.0", "host:port", "0.0.0.0:0", "0.0.0.0:70000"} {
		e.Web.Listen = l
		if err := e.Validate(); err == nil {
			t.Errorf("%s must still be refused", l)
		}
	}
}

func TestValidateRejectsAnIncompleteSignIn(t *testing.T) {
	cases := map[string]func(*Config){
		"no owner":                  func(c *Config) { c.Auth.OwnerEmail = "" },
		"owner without at":          func(c *Config) { c.Auth.OwnerEmail = "owner" },
		"owner with two at":         func(c *Config) { c.Auth.OwnerEmail = "a@b@c" },
		"owner with a name":         func(c *Config) { c.Auth.OwnerEmail = "Jane <jane@example.com>" },
		"owner domain starts dot":   func(c *Config) { c.Auth.OwnerEmail = "jane@.example.com" },
		"session 0 hours":           func(c *Config) { c.Auth.SessionHours = 0 },
		"session over a week":       func(c *Config) { c.Auth.SessionHours = 169 },
		"no way to sign in":         func(c *Config) { c.Auth.PasswordLogin, c.Auth.SSOServer = false, "" },
		"no api address":            func(c *Config) { c.Auth.DashAPIURL = "" },
		"api address without http":  func(c *Config) { c.Auth.DashAPIURL = "dash.example.com/api" },
		"api address ftp":           func(c *Config) { c.Auth.DashAPIURL = "ftp://dash.example.com/api" },
		"api address with a query":  func(c *Config) { c.Auth.DashAPIURL = "http://dash.example.com/api?x=1" },
		"no api key and no salt":    func(c *Config) { c.Auth.DashAPIKey, c.Auth.DashAPISalt = " ", "  " },
		"an api key with a space":   func(c *Config) { c.Auth.DashAPIKey = "dak_abcdefgh secret" },
		"sso without a key":         func(c *Config) { c.Auth.SSOKey = "" },
		"no users host":             func(c *Config) { c.Auth.Users.Host = "" },
		"users port 0":              func(c *Config) { c.Auth.Users.Port = 0 },
		"no users database":         func(c *Config) { c.Auth.Users.Database = "" },
		"no users user":             func(c *Config) { c.Auth.Users.User = "" },
		"users table with a quote":  func(c *Config) { c.Auth.Users.Table = `T"x` },
		"users table with a dot":    func(c *Config) { c.Auth.Users.Table = "auth.t_user_all" },
		"users schema with a space": func(c *Config) { c.Auth.Users.Schema = "my schema" },
		"users sslmode":             func(c *Config) { c.Auth.Users.SSLMode = "maybe" },
		"redis port 0":              func(c *Config) { c.Auth.Redis.Host, c.Auth.Redis.Port = "127.0.0.1", 0 },
		"redis db negative":         func(c *Config) { c.Auth.Redis.Host, c.Auth.Redis.DB = "127.0.0.1", -1 },
	}
	for name, mutate := range cases {
		c := enabledConfig()
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
	// what may stay empty
	c := enabledConfig()
	c.Auth.SSOServer, c.Auth.SSOKey = "", ""
	c.Auth.Users.Schema = ""
	if err := c.Validate(); err != nil {
		t.Errorf("no Windows sign-in, no schema: %v", err)
	}
	c = enabledConfig()
	c.Auth.PasswordLogin = false
	if err := c.Validate(); err != nil {
		t.Errorf("only the Windows sign-in is a way in: %v", err)
	}
	c = enabledConfig()
	c.Auth.Users.Schema, c.Auth.Users.Table = "auth", "t_user_all"
	if err := c.Validate(); err != nil {
		t.Errorf("a schema and a lower case table: %v", err)
	}
	c = enabledConfig()
	c.Auth.DashAPIKey, c.Auth.DashAPISalt = "dak_abcdefgh_secret", ""
	if err := c.Validate(); err != nil {
		t.Errorf("with a key the salt is not needed: %v", err)
	}
	// the sign-in settings are only judged when the sign-in is on
	d := Default()
	d.Auth.OwnerEmail = "nonsense"
	if err := d.Validate(); err != nil {
		t.Errorf("switched off, nothing of auth is checked: %v", err)
	}
}

func TestValidateRejectsWhatCannotWorkInTheWebSettings(t *testing.T) {
	cases := map[string]func(*Config){
		"base path with dots":      func(c *Config) { c.Web.BasePath = "/a/../b" },
		"base path with two slash": func(c *Config) { c.Web.BasePath = "/a//b" },
		"base path with a space":   func(c *Config) { c.Web.BasePath = "/a b" },
		"base path with a query":   func(c *Config) { c.Web.BasePath = "/a?b" },
		"base path unnormalised":   func(c *Config) { c.Web.BasePath = "/a/" },
		"proxy that is no address": func(c *Config) { c.Web.TrustedProxies = []string{"nginx"} },
		"proxy with a bad mask":    func(c *Config) { c.Web.TrustedProxies = []string{"10.0.0.0/40"} },
		"host with a scheme":       func(c *Config) { c.Web.AllowedHosts = []string{"http://mail.example.com"} },
		"host with a port":         func(c *Config) { c.Web.AllowedHosts = []string{"mail.example.com:8080"} },
		"host with a path":         func(c *Config) { c.Web.AllowedHosts = []string{"mail.example.com/x"} },
		"empty host":               func(c *Config) { c.Web.AllowedHosts = []string{""} },
		"photo on another host":    func(c *Config) { c.Web.PhotoURLTemplate = "https://x.example.com/{ee_code}.webp" },
		"photo protocol relative":  func(c *Config) { c.Web.PhotoURLTemplate = "//x.example.com/{ee_code}.webp" },
		"photo without the code":   func(c *Config) { c.Web.PhotoURLTemplate = "/api/static/hr/photo.webp" },
	}
	for name, mutate := range cases {
		c := Default()
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
	c := Default()
	c.Web.PhotoURLTemplate = ""
	c.Web.AllowedHosts = []string{"mail.example.com", "[::1]", "10.1.2.3"}
	c.Web.BasePath = "/maillens"
	if err := c.Validate(); err != nil {
		t.Errorf("an empty photo template switches the pictures off, and these are fine: %v", err)
	}
}

func TestSettingsPeopleTypeAreTidied(t *testing.T) {
	cfg, err := parse([]byte(`{
		"web": {"base_path": "maillens/", "allowed_hosts": [" Mail.Example.COM "], "trusted_proxies": [" 10.0.0.0/8 "], "photo_url_template": " /api/static/hr/{ee_code}.webp "},
		"auth": {"owner_email": "  Jane.Doe@Example.COM "}
	}`), "x.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Web.BasePath != "/maillens" {
		t.Errorf("base path %q", cfg.Web.BasePath)
	}
	if len(cfg.Web.AllowedHosts) != 1 || cfg.Web.AllowedHosts[0] != "mail.example.com" {
		t.Errorf("allowed hosts %q", cfg.Web.AllowedHosts)
	}
	if cfg.Auth.OwnerEmail != "jane.doe@example.com" {
		t.Errorf("owner %q", cfg.Auth.OwnerEmail)
	}
	if cfg.Web.PhotoURLTemplate != "/api/static/hr/{ee_code}.webp" || cfg.Web.TrustedProxies[0] != "10.0.0.0/8" {
		t.Errorf("web %+v", cfg.Web)
	}
	for in, want := range map[string]string{"": "", "/": "", " / ": "", "a": "/a", "/a/": "/a", "/a/b//": "/a/b"} {
		if got := normalizeBasePath(in); got != want {
			t.Errorf("normalizeBasePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTrustedProxiesBecomeNetworks(t *testing.T) {
	w := Web{TrustedProxies: []string{"127.0.0.1", "::1", "10.1.2.0/24", "::ffff:192.168.0.9", "10.1.2.77/24"}}
	got, err := w.ProxyPrefixes()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"127.0.0.1/32", "::1/128", "10.1.2.0/24", "192.168.0.9/32", "10.1.2.0/24"}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i].String() != want[i] {
			t.Errorf("%d: %s, want %s", i, got[i], want[i])
		}
	}
	if !got[2].Contains(netip.MustParseAddr("10.1.2.200")) || got[2].Contains(netip.MustParseAddr("10.1.3.1")) {
		t.Error("the network does not contain what it should")
	}
}

// The account database is found like the index database: one connection string, parsed as it is.
func TestTheAccountDatabaseTargetSurvivesTheDriverParser(t *testing.T) {
	u := enabledConfig().Auth.Users
	u.Host, u.Port, u.Database, u.User, u.Password = "10.0.0.7", 5439, "Auth", "rea@der", `p@ss:w/rd#?%&=`
	pc, err := pgxpool.ParseConfig(u.DSN())
	if err != nil {
		t.Fatalf("the driver must accept the string: %v", err)
	}
	cc := pc.ConnConfig
	if cc.Host != "10.0.0.7" || cc.Port != 5439 || cc.Database != "Auth" || cc.User != "rea@der" || cc.Password != u.Password {
		t.Errorf("the driver read a different target: host=%s port=%d db=%q user=%q", cc.Host, cc.Port, cc.Database, cc.User)
	}
	for i, fb := range cc.Fallbacks {
		if fb.Host != "10.0.0.7" || fb.Port != 5439 {
			t.Errorf("fallback %d points to %s:%d instead of the configured server", i, fb.Host, fb.Port)
		}
	}
}

func TestRedisAddress(t *testing.T) {
	for r, want := range map[Redis]string{
		{Host: "127.0.0.1", Port: 6379}: "127.0.0.1:6379",
		{Host: "::1", Port: 6380}:       "[::1]:6380",
		{Host: "redis.local", Port: 1}:  "redis.local:1",
	} {
		if got := r.Addr(); got != want {
			t.Errorf("%+v: %q, want %q", r, got, want)
		}
	}
}

// The example file shows every key of the sign-in, so that nobody has to read the source to find one.
func TestTheExampleFileListsTheSignInKeys(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "maillens.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, key := range []string{
		`"auth"`, `"enabled"`, `"owner_email"`, `"session_hours"`, `"password_login"`, `"dash_api_url"`, `"dash_api_salt"`,
		`"sso_server"`, `"sso_key"`, `"dash_api_key"`, `"sso_require_same_ip"`, `"users"`, `"table"`, `"redis"`,
		`"base_path"`, `"trusted_proxies"`, `"allowed_hosts"`, `"photo_url_template"`,
	} {
		if !strings.Contains(text, key) {
			t.Errorf("the example file does not show %s", key)
		}
	}
}
