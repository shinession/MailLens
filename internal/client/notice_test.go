package client

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"maillens/internal/ingest"
	"maillens/internal/model"
)

// clientNotice is a notice that this computer sends, filled in completely.
func clientNotice() NoticeChoice {
	return NoticeChoice{
		Enabled: true, Via: NoticeByClient, To: "jane@example.com", AfterMinutes: 10, MaxAgeMinutes: 60, BodyChars: 300,
		Host: "mail.example.com", Port: 587, Security: "starttls", User: "jane", Password: "pw", From: "jane@example.com",
	}
}

func choicesWith(n NoticeChoice) Choices {
	return Choices{MailboxName: "Jane", Mode: model.MailboxPrivate, Attachments: ingest.AttachNone, Notice: n}
}

func TestTheChecksOfTheNotice(t *testing.T) {
	ok := clientNotice()
	byServer := NoticeChoice{Enabled: true, Via: NoticeByServer, To: " jane@example.com ", AfterMinutes: 1, MaxAgeMinutes: 4320, BodyChars: 0}
	off := NoticeChoice{Via: "nonsense", AfterMinutes: -3} // a notice that is off is not looked at
	noLogin := ok
	noLogin.User, noLogin.Password = "", ""
	kept := ok
	kept.Password, kept.PasswordSet = "", true
	for name, n := range map[string]NoticeChoice{"client": ok, "server": byServer, "off": off, "no login": noLogin, "kept password": kept} {
		c := choicesWith(n)
		if err := c.Check(false, true); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]func(*NoticeChoice){
		"no_server_notices": func(n *NoticeChoice) { n.Via = NoticeByServer },
		"choose_via":        func(n *NoticeChoice) { n.Via = "" },
		"notice_to":         func(n *NoticeChoice) { n.To = "jane" },
		"notice_after":      func(n *NoticeChoice) { n.AfterMinutes = 721 },
		"notice_max_age":    func(n *NoticeChoice) { n.MaxAgeMinutes = n.AfterMinutes },
		"notice_body":       func(n *NoticeChoice) { n.BodyChars = 2001 },
		"smtp_host":         func(n *NoticeChoice) { n.Host = "" },
		"smtp_port":         func(n *NoticeChoice) { n.Port = 0 },
		"smtp_security":     func(n *NoticeChoice) { n.Security = "ssl" },
		"smtp_from":         func(n *NoticeChoice) { n.From = "" },
		"smtp_login":        func(n *NoticeChoice) { n.Password = "" },
	}
	for code, spoil := range bad {
		n := clientNotice()
		spoil(&n)
		c := choicesWith(n)
		if err := c.Check(false, code != "no_server_notices"); errorCode(err) != code {
			t.Errorf("%s: %v (%s)", code, err, errorCode(err))
		}
	}
	n := clientNotice()
	n.Host = "mail.example.com:25"
	c := choicesWith(n)
	if err := c.Check(false, true); errorCode(err) != "smtp_host" {
		t.Errorf("a host with a port: %v", err)
	}
	// a notice the page sends needs no mail server at all
	n = byServer
	n.Host, n.Port, n.Security = "", 0, ""
	if c := choicesWith(n); c.Check(false, true) != nil {
		t.Error("the page's notice asked for a mail server")
	}
}

func TestThePasswordOfTheMailServerIsKeptProtectedAndOnlyForItsServerAndUser(t *testing.T) {
	d := Dirs{Roaming: filepath.Join(t.TempDir(), "roaming")}
	s, err := LoadSettings(d)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Apply(choicesWith(clientNotice())); err != nil {
		t.Fatal(err)
	}
	if s.Notice.SMTP.Password == "" || strings.Contains(s.Notice.SMTP.Password, "pw") && s.Notice.SMTP.Password == "pw" {
		t.Fatalf("the password is kept as %q", s.Notice.SMTP.Password)
	}
	if err := SaveSettings(d, s); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(d.Roaming, "client.json"))
	if strings.Contains(string(raw), `"pw"`) {
		t.Fatalf("the password is in the file in clear:\n%s", raw)
	}
	s, _ = LoadSettings(d)
	if s.smtpPassword() != "pw" {
		t.Fatalf("the password read back is %q", s.smtpPassword())
	}
	// the window never gets it, only that there is one
	if nc := s.noticeChoice(); nc.Password != "" || !nc.PasswordSet || nc.Host != "mail.example.com" {
		t.Errorf("%+v", nc)
	}

	// an empty password keeps it for the same server and user (the host in other letters is the same server)
	same := clientNotice()
	same.Password, same.Host = "", "MAIL.example.com"
	if !s.keepsPassword(same) {
		t.Fatal("the same server and user do not keep the password")
	}
	_ = s.Apply(choicesWith(same))
	if s.smtpPassword() != "pw" {
		t.Errorf("kept: %q", s.smtpPassword())
	}
	// another server or another user: the password is not sent there, it goes
	for name, change := range map[string]func(*NoticeChoice){
		"server": func(n *NoticeChoice) { n.Host = "evil.example.com" },
		"user":   func(n *NoticeChoice) { n.User = "bob" },
		"none":   func(n *NoticeChoice) { n.User = "" },
	} {
		s2 := s
		n := clientNotice()
		n.Password = ""
		change(&n)
		if s2.keepsPassword(n) {
			t.Errorf("%s: the password would be kept", name)
		}
		_ = s2.Apply(choicesWith(n))
		if s2.Notice.SMTP.Password != "" {
			t.Errorf("%s: the password stayed", name)
		}
	}
	// a new password replaces it
	n := clientNotice()
	n.Password = "new"
	_ = s.Apply(choicesWith(n))
	if s.smtpPassword() != "new" {
		t.Errorf("replaced: %q", s.smtpPassword())
	}
}

func TestSettingsWithoutANoticeGetItsDefaults(t *testing.T) {
	d := Dirs{Roaming: filepath.Join(t.TempDir(), "roaming")}
	s, _ := LoadSettings(d)
	if s.Notice.AfterMinutes != 10 || s.Notice.MaxAgeMinutes != 60 || s.Notice.BodyChars != 300 || s.Notice.SMTP.Port != 587 || s.Notice.Enabled {
		t.Errorf("new settings: %+v", s.Notice)
	}
	// the settings of 0.3.2 have no notice
	_ = os.MkdirAll(d.Roaming, 0o700)
	_ = os.WriteFile(filepath.Join(d.Roaming, "client.json"), []byte(`{"server": "http://server/maillens", "pst": true, "started": true}`), 0o600)
	s, err := LoadSettings(d)
	if err != nil || s.Notice.AfterMinutes != 10 || s.Notice.BodyChars != 300 || !s.Started {
		t.Errorf("0.3.2 settings: %+v %v", s, err)
	}
	// a notice that was filled in keeps a text of no characters
	s.Notice = Notice{Enabled: true, Via: NoticeByServer, To: "jane@example.com", AfterMinutes: 5, MaxAgeMinutes: 30, BodyChars: 0}
	_ = SaveSettings(d, s)
	s, _ = LoadSettings(d)
	if s.Notice.BodyChars != 0 || s.Notice.AfterMinutes != 5 {
		t.Errorf("read back: %+v", s.Notice)
	}
}

func TestTheLookOfTheWindow(t *testing.T) {
	a := newTestApp(t)
	if theme, size, _ := a.Look(); theme != "" || size != DefaultTextSize {
		t.Fatalf("%q %d", theme, size)
	}
	a.SetLook("dark", 0)
	a.SetLook("", 6)
	a.SetLook("purple", 99) // neither is one: nothing changes
	if theme, size, _ := a.Look(); theme != "dark" || size != 6 {
		t.Fatalf("%q %d", theme, size)
	}
	s, _ := LoadSettings(a.opt.Dirs)
	if s.Theme != "dark" || s.TextSize != 6 {
		t.Errorf("saved: %q %d", s.Theme, s.TextSize)
	}
	a.SetLook("system", MaxTextSize)
	if theme, size, _ := a.Look(); theme != "" || size != MaxTextSize {
		t.Errorf("%q %d", theme, size)
	}
	if st := a.State(); st.Theme != "" || st.TextSize != MaxTextSize {
		t.Errorf("state %q %d", st.Theme, st.TextSize)
	}
}

func TestThePageOfTheWindowComesInTheLookOfTheSettings(t *testing.T) {
	app := newTestApp(t)
	ui, err := NewUI(app)
	if err != nil {
		t.Fatal(err)
	}
	defer ui.Close()
	jar, _ := cookiejar.New(nil)
	browser := &http.Client{Jar: jar}
	page := func(path string) string {
		t.Helper()
		resp, err := browser.Get(path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
		return string(b)
	}
	if p := page(ui.StartURL()); !strings.Contains(p, `<html lang="zh" data-size="4">`) {
		t.Errorf("the first page: %s", firstLine(p))
	}
	post := func(path, body string) (int, string) {
		req, _ := http.NewRequest("POST", "http://"+ui.host+path, strings.NewReader(body))
		req.Header.Set(uiHeader, "1")
		resp, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if c, _ := post("/api/look", `{"theme": "dark"}`); c != 200 {
		t.Fatalf("theme: %d", c)
	}
	if c, _ := post("/api/look", `{"text_size": 6}`); c != 200 {
		t.Fatalf("size: %d", c)
	}
	app.SetLang("en")
	for _, path := range []string{"/", "/index.html"} {
		if p := page("http://" + ui.host + path); !strings.Contains(p, `<html lang="en" data-size="6" data-theme="dark">`) {
			t.Errorf("%s: %s", path, firstLine(p))
		}
	}
	// the test of the notice says what is wrong in the words of the window, and the window keeps no error of it
	if c, body := post("/api/notice/test", `{"via": "client", "to": "nobody"}`); c != 400 || !strings.Contains(body, `"code":"notice_to"`) || app.State().Error != "" {
		t.Errorf("a test to nobody: %d %s", c, body)
	}
	if c, body := post("/api/notice/test", `{"via": "server", "to": "jane@example.com"}`); c != 400 || !strings.Contains(body, `"code":"no_server_notices"`) {
		t.Errorf("a test through a page that sends none: %d %s", c, body)
	}
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "<html") {
			return l
		}
	}
	return s
}
