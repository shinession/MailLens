package client

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"maillens/internal/ingest"
	"maillens/internal/model"
)

func TestTheAddressOfAPage(t *testing.T) {
	for in, want := range map[string]string{
		"http://server/maillens":    "http://server/maillens",
		"http://server/maillens/":   "http://server/maillens",
		" server/maillens ":         "http://server/maillens",
		"https://server:8443/":      "https://server:8443",
		"http://10.0.0.1/maillens/": "http://10.0.0.1/maillens",
	} {
		if got, err := NormalizeServer(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"", "ftp://server", "http://", "http://user:pw@server/x", "http://server/?a=1", "http://server/#x"} {
		if got, err := NormalizeServer(bad); err == nil {
			t.Errorf("%q was taken as %q", bad, got)
		}
	}
}

func TestThePresetNextToTheProgram(t *testing.T) {
	dir := t.TempDir()
	exeDir := filepath.Join(dir, "bin")
	if Preset(exeDir) != "" {
		t.Error("a preset without a file")
	}
	_ = os.MkdirAll(filepath.Join(dir, "config"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "config", "client.json"), []byte(`{"server": "server/maillens/"}`), 0o600)
	if got := Preset(exeDir); got != "http://server/maillens" {
		t.Errorf("the preset one folder up: %q", got)
	}
	_ = os.MkdirAll(filepath.Join(exeDir, "config"), 0o700)
	_ = os.WriteFile(filepath.Join(exeDir, "config", "client.json"), []byte(`{"server": "ftp://nope"}`), 0o600)
	if got := Preset(exeDir); got != "http://server/maillens" {
		t.Errorf("a preset that is not an address next to the program wins: %q", got)
	}
}

func TestTheSettingsKeepTheTokenProtected(t *testing.T) {
	d := Dirs{Roaming: filepath.Join(t.TempDir(), "roaming")}
	s, err := LoadSettings(d)
	if err != nil || !s.PST || s.Server != "" {
		t.Fatalf("no settings yet: %+v %v", s, err)
	}
	s.Server, s.EE = "http://server/maillens", "JANE01"
	if err := s.SetToken("mlc_secret"); err != nil {
		t.Fatal(err)
	}
	if err := SaveSettings(d, s); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(d.Roaming, "client.json"))
	if strings.Contains(string(raw), "mlc_secret") {
		t.Error("the file holds the token as it is")
	}
	back, err := LoadSettings(d)
	if err != nil || back.PlainToken() != "mlc_secret" || back.EE != "JANE01" {
		t.Errorf("read back: %+v %q %v", back, back.PlainToken(), err)
	}
	back.Token = "bm90IHByb3RlY3RlZA==" // a token that this computer did not protect
	if back.PlainToken() != "" {
		t.Error("a token that cannot be read is used")
	}
	back.SignedOut()
	if back.Token != "" || back.EE != "" || back.Started || back.Server == "" {
		t.Errorf("after the sign-out: %+v", back)
	}
	if err := os.WriteFile(filepath.Join(d.Roaming, "client.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSettings(d); err == nil {
		t.Error("a broken file was read")
	}
}

func TestTheChoicesOfTheSetUp(t *testing.T) {
	ok := []Choices{
		{Mode: model.MailboxPrivate, Attachments: ingest.AttachServer},
		{Mode: model.MailboxShared, Attachments: ingest.AttachNone},
		{Mode: model.MailboxPrivate, Attachments: ingest.AttachFolder, Folder: `D:\MailLens`},
		{Mode: model.MailboxPrivate, Attachments: ingest.AttachFolder, Folder: `D:\MailLens`, FolderShared: `\\pc\mail`},
	}
	for _, c := range ok {
		if err := c.Check(true, true); err != nil {
			t.Errorf("%+v: %v", c, err)
		}
	}
	bad := map[string]struct {
		c     Choices
		keeps bool
		code  string
	}{
		"no mode":                    {Choices{Attachments: ingest.AttachNone}, true, "choose_mode"},
		"no place":                   {Choices{Mode: model.MailboxPrivate}, true, "choose_attachments"},
		"the page keeps none":        {Choices{Mode: model.MailboxPrivate, Attachments: ingest.AttachServer}, false, "no_server_attachments"},
		"no folder":                  {Choices{Mode: model.MailboxPrivate, Attachments: ingest.AttachFolder}, true, "choose_folder"},
		"a folder that is not whole": {Choices{Mode: model.MailboxPrivate, Attachments: ingest.AttachFolder, Folder: `MailLens`}, true, "choose_folder"},
		"a share that is none":       {Choices{Mode: model.MailboxPrivate, Attachments: ingest.AttachFolder, Folder: `D:\M`, FolderShared: `E:\M`}, true, "folder_share"},
	}
	for name, b := range bad {
		if err := b.c.Check(b.keeps, true); errorCode(err) != b.code {
			t.Errorf("%s: %v (code %q)", name, err, errorCode(err))
		}
	}
	for _, c := range []struct{ folder, shared, want string }{
		{`D:\M`, "", ""}, {`\\pc\m`, "", `\\pc\m`}, {`D:\M`, `\\pc\m`, `\\pc\m`},
	} {
		if got := pagesFolder(c.folder, c.shared); got != c.want {
			t.Errorf("pagesFolder(%q, %q) = %q", c.folder, c.shared, got)
		}
	}
}

func TestTheTimeBetweenTwoLooksForANewVersion(t *testing.T) {
	d := Dirs{Roaming: filepath.Join(t.TempDir(), "roaming")}
	if s, err := LoadSettings(d); err != nil || s.updateMinutes() != DefaultUpdateMinutes {
		t.Errorf("new settings: %d %v", s.UpdateMinutes, err)
	}
	_ = os.MkdirAll(d.Roaming, 0o700)
	for text, want := range map[string]int{
		`{"server": "http://server/maillens"}`: DefaultUpdateMinutes, // a file of 0.3.4: it does not say "off"
		`{"update_minutes": 0}`:                0,
		`{"update_minutes": 1}`:                1,
		`{"update_minutes": 1440}`:             1440,
		`{"update_minutes": 1441}`:             DefaultUpdateMinutes, // changed by hand to what the window does not take
		`{"update_minutes": -1}`:               DefaultUpdateMinutes,
	} {
		_ = os.WriteFile(d.settingsFile(), []byte(text), 0o600)
		s, err := LoadSettings(d)
		if err != nil || s.updateMinutes() != want {
			t.Errorf("%s: %d %v", text, s.updateMinutes(), err)
		}
		if err := SaveSettings(d, s); err != nil {
			t.Fatal(err)
		}
		if s, _ = LoadSettings(d); s.updateMinutes() != want {
			t.Errorf("%s: %d after it was saved", text, s.updateMinutes())
		}
	}
	// the choice of the window: a number, 0 for off, and none that leaves it as it is
	c := Choices{Mode: model.MailboxPrivate, Attachments: ingest.AttachNone}
	s := Settings{UpdateMinutes: 30}
	if err := s.Apply(c); err != nil || s.UpdateMinutes != 30 {
		t.Errorf("a choice without it: %d %v", s.UpdateMinutes, err)
	}
	for m, good := range map[int]bool{0: true, 1: true, 1440: true, -1: false, 1441: false} {
		c.UpdateMinutes = &m
		if err := c.Check(true, true); (err == nil) != good || (!good && errorCode(err) != "update_minutes") {
			t.Errorf("%d minutes: %v", m, err)
		}
		if err := s.Apply(c); err != nil || s.UpdateMinutes != m {
			t.Errorf("%d minutes: kept %d %v", m, s.UpdateMinutes, err)
		}
	}
}

func TestTheCodesOfTheErrors(t *testing.T) {
	for err, want := range map[error]string{
		ErrNotAllowed: "not_allowed", ErrSignedOut: "signed_out", ErrOff: "clients_off",
		&net.OpError{Op: "dial", Err: errors.New("refused")}:    "unreachable",
		coded("choose_mode", "x"):                               "choose_mode",
		&PageError{Status: 401, Text: "The password is wrong."}: "",
		nil: "",
	} {
		if got := errorCode(err); got != want {
			t.Errorf("errorCode(%v) = %q", err, got)
		}
	}
}
