package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDefaultIsValid(t *testing.T) {
	d := Default()
	if err := d.Validate(); err != nil {
		t.Fatalf("the defaults must be valid: %v", err)
	}
}

func TestParseKeepsDefaultsForMissingKeysAndListsUnknownKeys(t *testing.T) {
	cfg, err := parse([]byte(`{"postgres": {"database": "mail2", "password": "pw"}}`), filepath.Join(t.TempDir(), "config", "maillens.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Postgres.Database != "mail2" || cfg.Postgres.Host != "127.0.0.1" || cfg.Postgres.Port != 5432 || !cfg.Sync.MirrorDeletions {
		t.Errorf("defaults were not kept: %+v", cfg.Postgres)
	}
	if len(cfg.Unknown) != 0 {
		t.Errorf("no unknown key: %q", cfg.Unknown)
	}
	// A key that this version does not know is listed, not refused (a file of a newer version, or a misspelt key),
	// and the keys it knows still apply.
	cfg, err = parse([]byte(`{"postgres": {"databse": "typo", "password": "pw", "Port": 5433}, "a_section_of_a_newer_version": {"x": [1]},
		"web": {"office_open": {"pdf": ["pdf"]}}, "outlook": {"stores": ["mailbox"], "later": true}}`), filepath.Join(t.TempDir(), "config", "maillens.json"))
	if err != nil {
		t.Fatalf("unknown keys must not be refused: %v", err)
	}
	want := []string{"a_section_of_a_newer_version", "outlook.later", "postgres.databse", "web.office_open.pdf"}
	if !slices.Equal(cfg.Unknown, want) {
		t.Errorf("Unknown = %q, want %q", cfg.Unknown, want)
	}
	if cfg.Postgres.Database != Default().Postgres.Database || cfg.Postgres.Password != "pw" || cfg.Postgres.Port != 5433 {
		t.Errorf("known keys (a key in another case is known, as encoding/json takes it): %+v", cfg.Postgres)
	}
	// Ignoring the keys it does not know does not make a wrong value of a key it knows acceptable.
	for text, want := range map[string]string{
		`{"later": 1, "postgres": {"port": "5432"}}`:                  "port",
		`{"later": 1, "web": {"office_open": {"mode": "view"}}}`:      "ofv",
		`{"later": 1, "outlook": {"stores": "mailbox"}}`:              "stores",
		`{"later": 1, "postgres": {"password": "pw", "port": 70000}}`: "port",
	} {
		if _, err := parse([]byte(text), filepath.Join(t.TempDir(), "config", "maillens.json")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want an error about %q, got %v", text, want, err)
		}
	}
}

func TestCopiesOfMailInAnotherStoreAreSkippedByDefaultAndThatCanBeSwitchedOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "maillens.json")
	cfg, err := parse([]byte(`{}`), path)
	if err != nil || !cfg.Sync.SkipDuplicates {
		t.Fatalf("the default: %v %+v", err, cfg.Sync)
	}
	cfg, err = parse([]byte(`{"sync": {"skip_duplicates": false}}`), path)
	if err != nil || cfg.Sync.SkipDuplicates || !cfg.Sync.MirrorDeletions {
		t.Errorf("switched off, and nothing else changed: %v %+v", err, cfg.Sync)
	}
}

func TestOpeningAttachmentsInOfficeIsOnByDefaultAsAViewWithTheTypesOfDash(t *testing.T) {
	cfg, err := parse([]byte(`{"postgres": {"password": "pw"}}`), filepath.Join(t.TempDir(), "config", "maillens.json"))
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.Web.OfficeOpen
	if !o.Enabled || o.Mode != "ofv" {
		t.Errorf("on, and as a view: the file is a copy and nothing is saved back: %+v", o)
	}
	for prog, c := range map[string]struct{ got, want []string }{
		"excel": {o.Excel, DefaultOfficeTypes.Excel}, "word": {o.Word, DefaultOfficeTypes.Word}, "powerpoint": {o.PowerPoint, DefaultOfficeTypes.PowerPoint},
	} {
		if strings.Join(c.got, " ") != strings.Join(c.want, " ") || len(c.got) < 8 {
			t.Errorf("%s: %v", prog, c.got)
		}
	}
	// the lists are copies: a change of the configuration of one program does not reach the defaults
	cfg.Web.OfficeOpen.Excel[0] = "changed"
	if DefaultOfficeTypes.Excel[0] != "xlsx" || Default().Web.OfficeOpen.Excel[0] != "xlsx" {
		t.Error("the defaults were changed through a configuration")
	}

	// a file changes what it names and keeps the rest
	cfg, err = parse([]byte(`{"postgres": {"password": "pw"}, "web": {"office_open": {"mode": " OFE ", "word": [".DOCX", " rtf "], "excel": []}}}`),
		filepath.Join(t.TempDir(), "config", "maillens.json"))
	if err != nil {
		t.Fatal(err)
	}
	o = cfg.Web.OfficeOpen
	if !o.Enabled || o.Mode != "ofe" || strings.Join(o.Word, " ") != "docx rtf" || len(o.Excel) != 0 || len(o.PowerPoint) != len(DefaultOfficeTypes.PowerPoint) {
		t.Errorf("%+v", o)
	}
}

func TestOpeningAttachmentsInOfficeIsCheckedWhenTheFileIsLoaded(t *testing.T) {
	for name, c := range map[string]struct{ json, want string }{
		"a mode that is none":      {`{"mode": "view"}`, "ofv"},
		"an empty mode":            {`{"mode": ""}`, "ofv"},
		"a type with a dot inside": {`{"excel": ["x.lsx"]}`, "x.lsx"},
		"a type with a slash":      {`{"word": ["../doc"]}`, "web.office_open.word"},
		"an empty type":            {`{"word": [""]}`, "web.office_open.word"},
		"a type that is too long":  {`{"word": ["abcdefghijk"]}`, "abcdefghijk"},
		"one type in two programs": {`{"excel": ["csv"], "word": ["csv"]}`, "csv"},
	} {
		_, err := parse([]byte(`{"postgres": {"password": "pw"}, "web": {"office_open": `+c.json+`}}`), filepath.Join(t.TempDir(), "config", "maillens.json"))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// switched off, and with no types at all, is a valid way of not opening anything in Office
	if _, err := parse([]byte(`{"postgres": {"password": "pw"}, "web": {"office_open": {"enabled": false, "excel": [], "word": [], "powerpoint": []}}}`),
		filepath.Join(t.TempDir(), "config", "maillens.json")); err != nil {
		t.Error(err)
	}
}

func TestParseToleratesByteOrderMarkAndResolvesTheLogFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "maillens.json")
	cfg, err := parse(append([]byte{0xEF, 0xBB, 0xBF}, []byte(`{}`)...), path)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "logs"); cfg.Log.Dir != want {
		t.Errorf("log dir %q, want %q (relative to the folder above config)", cfg.Log.Dir, want)
	}
}

func TestPasswordFromTheEnvironmentWins(t *testing.T) {
	t.Setenv("MAILLENS_PG_PASSWORD", "from-env")
	cfg, err := parse([]byte(`{"postgres": {"password": "from-file"}}`), "x.json")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Postgres.Password != "from-env" {
		t.Errorf("password %q", cfg.Postgres.Password)
	}
}

func TestValidateRejectsWhatCannotWork(t *testing.T) {
	cases := map[string]func(*Config){
		"schema with upper case": func(c *Config) { c.Postgres.Schema = "MailLens" },
		"schema with a quote":    func(c *Config) { c.Postgres.Schema = `a"b` },
		"bad sslmode":            func(c *Config) { c.Postgres.SSLMode = "bogus" },
		"port 0":                 func(c *Config) { c.Postgres.Port = 0 },
		"no stores":              func(c *Config) { c.Outlook.Stores = nil },
		"unknown store":          func(c *Config) { c.Outlook.Stores = []string{"imap"} },
		"interval 0":             func(c *Config) { c.Sync.IntervalMinutes = 0 },
		"mass delete percent 0":  func(c *Config) { c.Sync.MassDeletePercent = 0 },
		"public listen address":  func(c *Config) { c.Web.Listen = "0.0.0.0:8765" },
		"listen without port":    func(c *Config) { c.Web.Listen = "127.0.0.1" },
		"lan listen address":     func(c *Config) { c.Web.Listen = "192.168.1.5:8765" },
		"page size 0":            func(c *Config) { c.Web.PageSize = 0 },
		"bad log level":          func(c *Config) { c.Log.Level = "loud" },
	}
	for name, mutate := range cases {
		c := Default()
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
}

func TestTheNewKeysHaveSensibleDefaults(t *testing.T) {
	d := Default()
	if !d.Sync.Background || !d.Sync.Incremental || !d.Sync.CheckFolderCounts || d.Sync.WatermarkOverlapMinutes != 30 || d.Sync.FullScanHours != 24 {
		t.Errorf("sync defaults: %+v", d.Sync)
	}
	a := d.Attachments
	if a.Dir != "" || a.MaxSizeMB != 0 || a.MinFreeMB != 2048 || a.SliceMinutes != 10 || a.GCIntervalHours != 24 || a.GCMinAgeHours != 24 {
		t.Errorf("attachment defaults: %+v", a)
	}
	for _, want := range []string{"exe", "js", "vbs", "ps1", "bat", "msi"} {
		if !a.SkipSet()[want] {
			t.Errorf("%s is skipped by default", want)
		}
	}
	for _, kept := range []string{"pdf", "xlsx", "xlsm", "docx", "msg", "zip"} {
		if a.SkipSet()[kept] {
			t.Errorf("%s is saved by default", kept)
		}
	}
	// a configuration must not be able to change the defaults of the program
	a.SkipTypes[0] = "changed"
	if DefaultSkipTypes[0] == "changed" {
		t.Error("the default list is shared")
	}
}

func TestTheAttachmentFolderIsResolvedLikeTheLogFolder(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config", "maillens.json")
	cfg, err := parse([]byte(`{"attachments": {"dir": "data\\attachments"}}`), path)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, `data\attachments`); cfg.Attachments.Dir != want {
		t.Errorf("a relative folder is relative to the folder above config: %q, want %q", cfg.Attachments.Dir, want)
	}
	abs := filepath.Join(t.TempDir(), "elsewhere")
	cfg, err = parse([]byte(`{"attachments": {"dir": `+strconvQuote(abs)+`}}`), path)
	if err != nil || cfg.Attachments.Dir != abs {
		t.Errorf("an absolute folder stays: %q %v", cfg.Attachments.Dir, err)
	}
	cfg, err = parse([]byte(`{"attachments": {"dir": "   "}}`), path)
	if err != nil || cfg.Attachments.Dir != "" {
		t.Errorf("blank means off: %q %v", cfg.Attachments.Dir, err)
	}
}

func strconvQuote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func TestSkipTypesAreNormalisedAndAnEmptyListSavesEverything(t *testing.T) {
	cfg, err := parse([]byte(`{"attachments": {"skip_types": [".EXE", " Js ", "vbs"]}}`), "x.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(cfg.Attachments.SkipTypes, ","); got != "exe,js,vbs" {
		t.Errorf("%q", got)
	}
	cfg, err = parse([]byte(`{"attachments": {"skip_types": []}}`), "x.json")
	if err != nil || len(cfg.Attachments.SkipTypes) != 0 || len(cfg.Attachments.SkipSet()) != 0 {
		t.Errorf("[] is a choice: %v %v", cfg.Attachments.SkipTypes, err)
	}
	if _, err := parse([]byte(`{"attachments": {"skip_types": ["e x"]}}`), "x.json"); err == nil {
		t.Error("a file type has letters and digits only")
	}
}

func TestValidateRejectsTheNewKeysThatCannotWork(t *testing.T) {
	cases := map[string]func(*Config){
		"negative overlap":     func(c *Config) { c.Sync.WatermarkOverlapMinutes = -1 },
		"overlap over a week":  func(c *Config) { c.Sync.WatermarkOverlapMinutes = 7*24*60 + 1 },
		"negative full scan":   func(c *Config) { c.Sync.FullScanHours = -1 },
		"negative max size":    func(c *Config) { c.Attachments.MaxSizeMB = -1 },
		"negative free":        func(c *Config) { c.Attachments.MinFreeMB = -1 },
		"negative gc interval": func(c *Config) { c.Attachments.GCIntervalHours = -1 },
		"negative gc min age":  func(c *Config) { c.Attachments.GCMinAgeHours = -1 },
		"skip type with a dot": func(c *Config) { c.Attachments.SkipTypes = []string{"a.b"} },
		"skip type too long":   func(c *Config) { c.Attachments.SkipTypes = []string{"abcdefghijk"} },
		"skip type upper case": func(c *Config) { c.Attachments.SkipTypes = []string{"EXE"} },
	}
	for name, mutate := range cases {
		c := Default()
		mutate(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
	c := Default()
	c.Sync.FullScanHours, c.Sync.WatermarkOverlapMinutes = 0, 0
	if err := c.Validate(); err != nil {
		t.Errorf("0 is allowed for both (every run scans completely, no overlap): %v", err)
	}
}

func TestLoopbackAddressesAreAccepted(t *testing.T) {
	for _, l := range []string{"127.0.0.1:8765", "localhost:8765", "[::1]:8765", "127.0.0.2:80"} {
		c := Default()
		c.Web.Listen = l
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", l, err)
		}
	}
}

// The password may hold characters that mean something in a URL. The whole target must survive the trip through the
// connection string and the parser of the driver, because it is the only place that builds the connection (a host or
// port patched into a parsed configuration would leave the fallbacks of the driver on localhost:5432).
func TestDSNSurvivesSpecialCharactersAndTheDriverParser(t *testing.T) {
	p := Default().Postgres
	p.Host, p.Port, p.Database, p.User, p.Password = "127.0.0.1", 55432, "mail db", "ma@il", `p@ss:w/rd#?%&=`
	dsn := p.DSN()

	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if pw, _ := u.User.Password(); pw != p.Password || u.User.Username() != p.User {
		t.Errorf("credentials did not survive: %q / %q", u.User.Username(), pw)
	}

	pc, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("the driver must accept the string: %v", err)
	}
	cc := pc.ConnConfig
	if cc.Host != "127.0.0.1" || cc.Port != 55432 || cc.Database != "mail db" || cc.User != "ma@il" || cc.Password != p.Password {
		t.Errorf("the driver read a different target: host=%s port=%d db=%q user=%q", cc.Host, cc.Port, cc.Database, cc.User)
	}
	for i, fb := range cc.Fallbacks {
		if fb.Host != "127.0.0.1" || fb.Port != 55432 {
			t.Errorf("fallback %d points to %s:%d instead of the configured server", i, fb.Host, fb.Port)
		}
	}
	if cc.RuntimeParams["application_name"] != "maillens" {
		t.Errorf("application_name %q", cc.RuntimeParams["application_name"])
	}
}

func TestLoadSaysWhatToDoWhenTheFileIsMissing(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.json"))
	if err == nil || !strings.Contains(err.Error(), "maillens.example.json") {
		t.Errorf("the error must name the example file, got %v", err)
	}
	if _, statErr := os.Stat("config"); statErr == nil {
		t.Log("a config folder exists in the test directory, which is fine")
	}
}

// The example file is what people copy: it must parse without a key that this version does not know, be valid, and say
// what the defaults say, so that it never drifts away from the program.
func TestTheExampleFileIsValidAndSaysWhatTheDefaultsSay(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "config", "maillens.example.json"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parse(data, filepath.Join(t.TempDir(), "config", "maillens.json"))
	if err != nil {
		t.Fatalf("the example file does not load: %v", err)
	}
	if len(cfg.Unknown) != 0 {
		t.Errorf("the example file has keys that the program does not know: %q", cfg.Unknown)
	}
	def := Default()
	cfg.Path, cfg.BaseDir, cfg.Log.Dir = "", "", def.Log.Dir // resolved against the folder of the file
	def.Web.Listen = cfg.Web.Listen
	if cfg.Web.Listen != "127.0.0.1:8765" {
		t.Errorf("web.listen %q", cfg.Web.Listen)
	}
	if got, want := fmt.Sprintf("%+v", *cfg), fmt.Sprintf("%+v", def); got != want {
		t.Errorf("the example file differs from the defaults:\n got %s\nwant %s", got, want)
	}
	if cfg.Postgres.Password != "" || cfg.Attachments.Dir != "" {
		t.Error("the example holds no password and no attachment folder")
	}
}

// The settings have no list of objects today; the walk looks inside one all the same, for the keys that come later.
func TestUnknownKeysInsideAListOfObjects(t *testing.T) {
	type entry struct {
		Name string `json:"name"`
	}
	type file struct {
		Entries []entry  `json:"entries"`
		Names   []string `json:"names"`
		Ignored string   `json:"-"`
	}
	got := unknownKeys([]byte(`{"entries": [{"name": "a"}, {"name": "b", "extra": 1}], "names": ["x"], "Ignored": "y", "-": 1}`),
		reflect.TypeFor[file](), "")
	slices.Sort(got)
	if want := []string{"-", "Ignored", "entries[1].extra"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestMailboxSection(t *testing.T) {
	c := Default()
	if c.Mailbox.Mode != "shared" {
		t.Errorf("the default mode is %q: every earlier version showed people the mail they are part of", c.Mailbox.Mode)
	}
	for _, mode := range []string{"shared", " Private "} {
		c := Default()
		c.Mailbox.Mode = mode
		if err := c.Validate(); err != nil {
			t.Errorf("%q: %v", mode, err)
		}
	}
	for name, change := range map[string]func(*Config){
		"another mode":        func(c *Config) { c.Mailbox.Mode = "public" },
		"no mode":             func(c *Config) { c.Mailbox.Mode = "" },
		"a long name":         func(c *Config) { c.Mailbox.Name = strings.Repeat("x", 101) },
		"a name of two lines": func(c *Config) { c.Mailbox.Name = "a\nb" },
	} {
		c := Default()
		change(&c)
		if err := c.Validate(); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}
