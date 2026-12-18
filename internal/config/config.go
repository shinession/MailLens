// Package config loads and validates the settings of maillens.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Config is the content of config\maillens.json. A key that the file leaves out keeps the value of Default.
type Config struct {
	Postgres    Postgres    `json:"postgres"`
	Outlook     Outlook     `json:"outlook"`
	Sync        Sync        `json:"sync"`
	Attachments Attachments `json:"attachments"`
	Web         Web         `json:"web"`
	Auth        Auth        `json:"auth"`
	Search      Search      `json:"search"`
	SMTP        SMTP        `json:"smtp"`
	Hooks       Hooks       `json:"hooks"`
	Log         Log         `json:"log"`
	Update      Update      `json:"update"`
	Mailbox     Mailbox     `json:"mailbox"`
	Clients     Clients     `json:"clients"`

	Path    string `json:"-"` // the file the settings came from
	BaseDir string `json:"-"` // relative paths in the settings are relative to this folder
	// Unknown names the keys of the file that this version does not know, as paths such as postgres.databse. They are
	// ignored, not refused: the file of a newer version must still start an older one, for example after a rollback.
	// "maillens check" and the log of the commands name them, so that a misspelt key is still seen. A known key with a
	// wrong value is still an error.
	Unknown []string `json:"-"`
}

// Postgres is the database that holds the index. The password may be left empty and given in the environment
// variable MAILLENS_PG_PASSWORD instead.
type Postgres struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	User     string `json:"user"`
	Password string `json:"password"`
	SSLMode  string `json:"sslmode"`
	// Schema holds every table. One schema belongs to one mailbox: the first sync binds it to the primary mailbox of
	// the Outlook it reads, and a sync of another mailbox into the same schema is refused. Give every mailbox its own
	// schema.
	Schema string `json:"schema"`
}

// Outlook selects what is read from the local Outlook.
type Outlook struct {
	// Stores to index: "mailbox" is the primary Exchange mailbox, "pst" are the data files attached to the profile.
	Stores []string `json:"stores"`
	// ExcludeFolders are folder names or paths (without the store name, for example "Inbox\\Newsletters") that are left
	// out with everything below them. Deleted Items, Junk E-mail, Drafts and Outbox are always left out.
	ExcludeFolders []string `json:"exclude_folders"`
	// StartIfNeeded starts Outlook when it is not running. By default maillens only connects to a running Outlook.
	StartIfNeeded bool `json:"start_if_needed"`
}

// Sync controls the synchronisation of the index with the mailbox.
type Sync struct {
	// Background makes "maillens serve" keep the index up to date: a thread syncs every IntervalMinutes. Switch it off
	// on a machine that only searches (or start "serve -no-sync").
	Background      bool `json:"background"`
	IntervalMinutes int  `json:"interval_minutes"` // between the end of a run and the start of the next
	PauseMS         int  `json:"pause_ms"`         // pause after every message read, to keep Outlook responsive
	BodyMaxChars    int  `json:"body_max_chars"`   // longer bodies are cut
	BatchSize       int  `json:"batch_size"`       // messages per database write
	// MirrorDeletions removes a message from the index when it is gone from Outlook, so that the index equals the
	// mailbox. A run that would remove more than MassDeletePercent of the index and more than MassDeleteMin
	// messages is refused unless "maillens sync -allow-mass-delete" is used: it points to a store that is missing.
	MirrorDeletions   bool `json:"mirror_deletions"`
	MassDeletePercent int  `json:"mass_delete_percent"`
	MassDeleteMin     int  `json:"mass_delete_min"`
	// SkipDuplicates leaves a new item out of the index when the index holds the same mail already: an item of a .pst
	// whose mail another store holds (the same Message-ID, time of delivery and subject, the mailbox first), and an item
	// whose mail the index holds in a message that arrived first (the same Message-ID, subject and text: a mail that was
	// backed up into a .pst is one mail, and so is a mail that was delivered to its own sender, in Sent Items and in the
	// folder it was delivered to). "maillens dedupe" removes the copies that are in the index already.
	SkipDuplicates bool `json:"skip_duplicates"`

	// Incremental makes a run read only what changed since the watermark of every folder (the newest modification time
	// it saw) instead of the whole folder. Deletions and moves cannot be seen that way, so a folder is scanned
	// completely when its item count changed (CheckFolderCounts) and at least every FullScanHours. With Incremental off
	// every run scans everything.
	Incremental bool `json:"incremental"`
	// WatermarkOverlapMinutes is how far before the watermark a scan starts, so that an item whose clock or arrival was a
	// little late is still seen.
	WatermarkOverlapMinutes int `json:"watermark_overlap_minutes"`
	// FullScanHours is the longest time a folder goes without a complete scan. 0 scans completely in every run.
	FullScanHours     int  `json:"full_scan_hours"`
	CheckFolderCounts bool `json:"check_folder_counts"`
}

// DefaultSkipTypes are the extensions of programs and scripts. They are not saved by default: nobody should run one
// from the attachment folder by accident, and antivirus programs delete them there.
var DefaultSkipTypes = []string{
	"exe", "dll", "com", "scr", "pif", "msi", "msp", "bat", "cmd", "ps1", "vbs", "vbe", "js", "jse", "wsf", "wsh",
	"hta", "jar", "lnk", "reg", "cpl",
}

// Attachments says where the files of the attachments are kept. Without Dir the attachments are not saved and the
// index only knows their names.
type Attachments struct {
	// Dir is the folder of the files. A relative path is relative to the folder above config. A file is kept once
	// however many mails carry it: its name is the MD5 of its content and its type, <md5>.<type>.
	Dir string `json:"dir"`
	// SkipTypes are the file types (extensions without the dot) that are not saved. The index records their name and
	// that they were skipped. [] saves everything.
	SkipTypes []string `json:"skip_types"`
	MaxSizeMB int      `json:"max_size_mb"` // a larger attachment is not saved; 0 for no limit
	MinFreeMB int      `json:"min_free_mb"` // saving stops when the disk has less free space than this
	// SliceMinutes limits how long one run of "serve" spends on attachments: the rest waits for the next run, which
	// first looks for new mail again (a first run over a large index would otherwise keep new mail waiting for hours).
	// 0 for no limit. "maillens sync" is not limited.
	SliceMinutes int `json:"slice_minutes"`
	// GCIntervalHours is how often "serve" removes the files that no mail refers to any more; 0 leaves that to
	// "maillens gc". GCMinAgeHours spares files younger than that.
	GCIntervalHours int `json:"gc_interval_hours"`
	GCMinAgeHours   int `json:"gc_min_age_hours"`
}

// Web is the search page. Without the auth settings it only listens on the loopback interface: the index holds the text
// of all mail and a page without a sign-in must not be reachable from other computers.
type Web struct {
	// Listen is host:port. It must be a loopback address unless auth.enabled is true.
	Listen   string `json:"listen"`
	PageSize int    `json:"page_size"`
	// BasePath is the address prefix when a reverse proxy serves the page below a path, for example "/maillens". It is
	// empty when the page is served at the root of its address. The prefix is kept by the proxy (the program answers
	// below it).
	BasePath string `json:"base_path"`
	// TrustedProxies are the reverse proxies (addresses or networks) whose X-Forwarded-For header is believed. The
	// address of the browser is taken from it only for a connection that comes from one of them.
	TrustedProxies []string `json:"trusted_proxies"`
	// AllowedHosts are the host names the page answers to when auth.enabled is true; empty answers to any. Without the
	// auth settings only loopback names are accepted, whatever this says.
	AllowedHosts []string `json:"allowed_hosts"`
	// PhotoURLTemplate is where the pictures of people are, {ee_code} is replaced by the employee code. It must be an
	// address below the same host (the page only loads pictures from itself). Empty shows the initials only.
	PhotoURLTemplate string `json:"photo_url_template"`
	// OfficeOpen lets a click on the name of an Excel, Word or PowerPoint attachment open it in that program.
	OfficeOpen OfficeOpen `json:"office_open"`
}

// OfficeOpen is the opening of attachments in Office. The page asks this program for a link that is good for ten minutes
// and hands it to Office through the address scheme of the program (ms-excel:, ms-word: or ms-powerpoint:), the way the
// Dash application does. It needs the Office programs on the computer of the person who reads the mail, and
// attachments.dir.
type OfficeOpen struct {
	Enabled bool `json:"enabled"`
	// Mode is how Office opens the file: "ofv" (view: the file is only read) or "ofe" (edit). A file that is opened from an
	// address is a copy, so what is edited is not saved back into the mail either way.
	Mode string `json:"mode"`
	// Excel, Word and PowerPoint are the file types (the extension, lower case, without the dot) that open in each
	// program. The lists are those of the Dash application. A type that is in none of them is downloaded.
	Excel      []string `json:"excel"`
	Word       []string `json:"word"`
	PowerPoint []string `json:"powerpoint"`
}

// DefaultOfficeTypes are the file types that the Dash application opens in Office (EXTENSION_DICT of its configuration).
var DefaultOfficeTypes = struct{ Excel, Word, PowerPoint []string }{
	Excel:      []string{"xlsx", "xls", "csv", "xlsm", "xlsb", "xltx", "xltm", "xlt", "xlam", "xla", "xlw", "xlr", "xlk"},
	Word:       []string{"doc", "docx", "docm", "dot", "dotm", "dotx", "odt", "rtf", "wps", "xml", "xps"},
	PowerPoint: []string{"ppt", "pptx", "ppsx", "pptm", "potx", "potm", "ppsm", "pps", "ppam", "ppa"},
}

// Mailbox describes the mailbox of this index in the register of its database, through which every page with a sign-in
// on that database shows it (docs/mailboxes.md): how the pages call it, who may see it when it is registered the first
// time, and where the pages find its attachment folder.
type Mailbox struct {
	// Name is how the pages call the mailbox; empty: the name of the mailbox in Outlook (its store key without "mailbox:").
	Name string `json:"name"`
	// Mode is who besides the owner may see the mail when the mailbox is registered the first time: "shared" (every
	// signed-in person sees the mail they are part of, as with every earlier version) or "private" (only the owner). After
	// that the owner changes it on the page; this setting does not change it again.
	Mode string `json:"mode"`
	// AttachmentsPath is the attachment folder as the other computers reach it (a share), for the pages of the other
	// computers; empty: attachments.dir as it is written here.
	AttachmentsPath string `json:"attachments_path"`
}

// Search tunes the queries.
type Search struct {
	// MaxCandidates is how many of the newest matches are ranked by relevance. Sorting by date is not limited.
	MaxCandidates int `json:"max_candidates"`
}

// Log is the log folder and level (debug, info, warn, error).
type Log struct {
	Dir   string `json:"dir"`
	Level string `json:"level"`
}

// Default returns the settings that a config file only has to override.
func Default() Config {
	return Config{
		Postgres: Postgres{Host: "127.0.0.1", Port: 5432, Database: "maillens", User: "maillens", SSLMode: "disable", Schema: "maillens"},
		Outlook:  Outlook{Stores: []string{"mailbox", "pst"}},
		Sync: Sync{
			Background: true, IntervalMinutes: 10, BodyMaxChars: 2_000_000, BatchSize: 50,
			MirrorDeletions: true, MassDeletePercent: 10, MassDeleteMin: 1000, SkipDuplicates: true,
			Incremental: true, WatermarkOverlapMinutes: 30, FullScanHours: 24, CheckFolderCounts: true,
		},
		Attachments: Attachments{
			SkipTypes: slices.Clone(DefaultSkipTypes), MinFreeMB: 2048, SliceMinutes: 10, GCIntervalHours: 24, GCMinAgeHours: 24,
		},
		Web: Web{
			Listen: "127.0.0.1:8765", PageSize: 50,
			TrustedProxies: []string{"127.0.0.1", "::1"}, PhotoURLTemplate: DefaultPhotoURLTemplate,
			OfficeOpen: OfficeOpen{
				Enabled: true, Mode: "ofv", Excel: slices.Clone(DefaultOfficeTypes.Excel), Word: slices.Clone(DefaultOfficeTypes.Word),
				PowerPoint: slices.Clone(DefaultOfficeTypes.PowerPoint),
			},
		},
		Auth: Auth{
			SessionHours: 24, PasswordLogin: true, SSORequireSameIP: true,
			Users: Users{Port: 5432, Database: "Auth", SSLMode: "disable", Table: "T_USER_ALL"},
			Redis: Redis{Port: 6379},
		},
		Search:  Search{MaxCandidates: 5000},
		SMTP:    SMTP{Port: 587, Security: SecurityStartTLS},
		Hooks:   Hooks{UnreadNotify: UnreadNotify{AfterMinutes: 10, MaxAgeMinutes: 60, BodyChars: 300}},
		Log:     Log{Dir: "logs", Level: "info"},
		Update:  Update{IntervalMinutes: 5},
		Mailbox: Mailbox{Mode: "shared"},
		Clients: Clients{MaxUploadMB: 100, TokenDays: 90, SchemaPrefix: "ml_", Notices: true},
	}
}

var (
	identRe = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)
	typeRe  = regexp.MustCompile(`^[a-z0-9]{1,10}$`)
)

// SkipSet returns the skipped file types as a set of lower case extensions without the dot.
func (a Attachments) SkipSet() map[string]bool {
	set := make(map[string]bool, len(a.SkipTypes))
	for _, t := range a.SkipTypes {
		set[normalizeType(t)] = true
	}
	return set
}

func normalizeType(t string) string {
	return strings.ToLower(strings.TrimLeft(strings.TrimSpace(t), "."))
}

// DefaultPath is where the config file is looked up when -config is not given: config\maillens.json next to the
// program, or one folder above it (the program may sit in bin\), or in the current folder (go run).
func DefaultPath() string {
	rel := filepath.Join("config", "maillens.json")
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		for _, base := range []string{dir, filepath.Dir(dir)} {
			p := filepath.Join(base, rel)
			if _, err := os.Stat(p); err == nil {
				return p
			}
		}
	}
	return rel
}

// Load reads and validates a config file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("config file %s does not exist: copy config\\maillens.example.json to config\\maillens.json and edit it", path)
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	return parse(data, path)
}

func parse(data []byte, path string) (*Config, error) {
	cfg := Default()
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}) // a byte order mark, written by some editors
	// Keys that this version does not know are left out and listed (Config.Unknown), not refused.
	if err := json.NewDecoder(bytes.NewReader(data)).Decode(&cfg); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	cfg.Unknown = unknownKeys(data, reflect.TypeFor[Config](), "")
	slices.Sort(cfg.Unknown)
	if v := os.Getenv("MAILLENS_PG_PASSWORD"); v != "" {
		cfg.Postgres.Password = v
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	cfg.Path = abs
	cfg.BaseDir = filepath.Dir(abs)
	if strings.EqualFold(filepath.Base(cfg.BaseDir), "config") {
		cfg.BaseDir = filepath.Dir(cfg.BaseDir)
	}
	if cfg.Log.Dir != "" && !filepath.IsAbs(cfg.Log.Dir) {
		cfg.Log.Dir = filepath.Join(cfg.BaseDir, cfg.Log.Dir)
	}
	if d := strings.TrimSpace(cfg.Attachments.Dir); d != "" && !filepath.IsAbs(d) {
		cfg.Attachments.Dir = filepath.Join(cfg.BaseDir, d)
	} else {
		cfg.Attachments.Dir = d
	}
	for i, t := range cfg.Attachments.SkipTypes {
		cfg.Attachments.SkipTypes[i] = normalizeType(t)
	}
	cfg.normalizeWebAndAuth()
	cfg.normalizeHooks()
	cfg.normalizeUpdate()
	cfg.normalizeClients()
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return &cfg, nil
}

// Validate checks the settings.
func (c *Config) Validate() error {
	p := c.Postgres
	switch {
	case strings.TrimSpace(p.Host) == "":
		return errors.New("postgres.host is empty")
	case p.Port < 1 || p.Port > 65535:
		return fmt.Errorf("postgres.port %d is out of range", p.Port)
	case strings.TrimSpace(p.Database) == "":
		return errors.New("postgres.database is empty")
	case strings.TrimSpace(p.User) == "":
		return errors.New("postgres.user is empty")
	case !identRe.MatchString(p.Schema):
		return fmt.Errorf("postgres.schema %q must be lower case letters, digits and underscores, starting with a letter or underscore", p.Schema)
	}
	switch p.SSLMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return fmt.Errorf("postgres.sslmode %q is not valid", p.SSLMode)
	}
	if len(c.Outlook.Stores) == 0 {
		return errors.New("outlook.stores is empty")
	}
	for _, s := range c.Outlook.Stores {
		if s != "mailbox" && s != "pst" {
			return fmt.Errorf(`outlook.stores: %q is not valid, use "mailbox" or "pst"`, s)
		}
	}
	s := c.Sync
	switch {
	case s.IntervalMinutes < 1:
		return errors.New("sync.interval_minutes must be at least 1")
	case s.PauseMS < 0:
		return errors.New("sync.pause_ms must not be negative")
	case s.BodyMaxChars < 1000:
		return errors.New("sync.body_max_chars must be at least 1000")
	case s.BatchSize < 1 || s.BatchSize > 1000:
		return errors.New("sync.batch_size must be between 1 and 1000")
	case s.MassDeletePercent < 1 || s.MassDeletePercent > 100:
		return errors.New("sync.mass_delete_percent must be between 1 and 100")
	case s.MassDeleteMin < 0:
		return errors.New("sync.mass_delete_min must not be negative")
	case s.WatermarkOverlapMinutes < 0 || s.WatermarkOverlapMinutes > 7*24*60:
		return errors.New("sync.watermark_overlap_minutes must be between 0 and 10080 (a week)")
	case s.FullScanHours < 0 || s.FullScanHours > 365*24:
		return errors.New("sync.full_scan_hours must be between 0 and 8760 (a year); 0 scans completely in every run")
	}
	a := c.Attachments
	switch {
	case a.MaxSizeMB < 0:
		return errors.New("attachments.max_size_mb must not be negative")
	case a.MinFreeMB < 0:
		return errors.New("attachments.min_free_mb must not be negative")
	case a.SliceMinutes < 0:
		return errors.New("attachments.slice_minutes must not be negative")
	case a.GCIntervalHours < 0:
		return errors.New("attachments.gc_interval_hours must not be negative")
	case a.GCMinAgeHours < 0:
		return errors.New("attachments.gc_min_age_hours must not be negative")
	}
	for _, t := range a.SkipTypes {
		if !typeRe.MatchString(t) {
			return fmt.Errorf("attachments.skip_types: %q is not a file type (letters and digits, at most 10, without the dot)", t)
		}
	}
	if err := c.validateWeb(); err != nil {
		return err
	}
	if err := c.validateAuth(); err != nil {
		return err
	}
	if c.Search.MaxCandidates < 100 {
		return errors.New("search.max_candidates must be at least 100")
	}
	if err := c.validateHooks(); err != nil {
		return err
	}
	switch strings.ToLower(c.Log.Level) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("log.level %q is not valid", c.Log.Level)
	}
	if err := c.validateMailbox(); err != nil {
		return err
	}
	if err := c.validateClients(); err != nil {
		return err
	}
	return c.validateUpdate()
}

// validateMailbox checks the mailbox section.
func (c *Config) validateMailbox() error {
	m := &c.Mailbox
	m.Name = strings.TrimSpace(m.Name)
	m.Mode = strings.ToLower(strings.TrimSpace(m.Mode))
	m.AttachmentsPath = strings.TrimSpace(m.AttachmentsPath)
	if m.Mode != "shared" && m.Mode != "private" {
		return fmt.Errorf(`mailbox.mode %q is not valid, use "shared" or "private"`, c.Mailbox.Mode)
	}
	if n := utf8.RuneCountInString(m.Name); n > 100 || strings.ContainsAny(m.Name, "\r\n\t") {
		return errors.New("mailbox.name must be one line of at most 100 characters")
	}
	return nil
}

// checkLoopback refuses an address that other computers could reach: the page shows the text of all mail and, without the
// auth settings, has no sign-in.
func checkLoopback(listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("%q is not host:port", listen)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port %q is not valid", port)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("%q is not a loopback address: without the auth settings the page has no sign-in, so it only listens on 127.0.0.1, ::1 or localhost (auth.enabled opens it to other computers)", host)
}

// checkListen checks the shape of host:port only; the host may be any address the machine has.
func checkListen(listen string) error {
	_, port, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("%q is not host:port", listen)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("port %q is not valid", port)
	}
	return nil
}

// DSN returns the whole database target as ONE connection string. Parse this string and nothing else: patching the
// host or port of an already parsed configuration leaves the fallback list of the driver on the defaults.
func (p Postgres) DSN() string { return p.DSNFor("maillens") }

// DSNFor is DSN with another application name, which the server shows for the connections in pg_stat_activity
// (copyindex uses its own, so that it can tell the connections of a running maillens from its own).
func (p Postgres) DSNFor(app string) string {
	u := url.URL{
		Scheme: "postgres",
		Host:   net.JoinHostPort(p.Host, strconv.Itoa(p.Port)),
		Path:   "/" + p.Database,
	}
	if p.Password != "" {
		u.User = url.UserPassword(p.User, p.Password)
	} else {
		u.User = url.User(p.User)
	}
	q := url.Values{}
	q.Set("sslmode", p.SSLMode)
	q.Set("application_name", app)
	q.Set("connect_timeout", "10")
	u.RawQuery = q.Encode()
	return u.String()
}

// unknownKeys names the keys of the JSON object raw that no field of the struct type t takes, matched the way
// encoding/json matches them (the name of the json tag, or of the field, in any case), and so inside the objects and the
// lists of objects of the keys it knows; path is put in front of every name. A value of another kind than t gives
// nothing here: decoding it is what reports it.
func unknownKeys(raw []byte, t reflect.Type, path string) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var unknown []string
	switch t.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil {
			return nil
		}
		for key, value := range fields {
			if f, ok := fieldOf(t, key); ok {
				unknown = append(unknown, unknownKeys(value, f.Type, path+key+".")...)
			} else {
				unknown = append(unknown, path+key)
			}
		}
	case reflect.Slice, reflect.Array:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return nil
		}
		list := strings.TrimSuffix(path, ".")
		for i, item := range items {
			unknown = append(unknown, unknownKeys(item, t.Elem(), fmt.Sprintf("%s[%d].", list, i))...)
		}
	}
	return unknown
}

// fieldOf finds the field of the struct type t that encoding/json fills from the key: the one whose name is the key,
// else the first whose name is the key in another case.
func fieldOf(t reflect.Type, key string) (reflect.StructField, bool) {
	var folded reflect.StructField
	found := false
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if !f.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if name == key {
			return f, true
		}
		if !found && strings.EqualFold(name, key) {
			folded, found = f, true
		}
	}
	return folded, found
}
