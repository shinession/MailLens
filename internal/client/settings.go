package client

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"maillens/internal/config"
	"maillens/internal/ingest"
	"maillens/internal/model"
)

// Settings are what the client remembers, in client.json in its folder of the profile of the person (Dirs.Roaming).
// The token is kept protected for the person on this computer (protect, DPAPI on Windows): a copy of the file on another
// computer or account cannot use it.
type Settings struct {
	Server string `json:"server"`
	Token  string `json:"token,omitempty"` // protected and base64
	Lang   string `json:"lang,omitempty"`  // "en" or "zh"; empty: the language of Windows

	// who the token is
	EE     string `json:"ee,omitempty"`
	Name   string `json:"name,omitempty"`
	Email  string `json:"email,omitempty"`
	Schema string `json:"schema,omitempty"`

	// the choices of the person (the window of the set up)
	MailboxName  string `json:"mailbox_name,omitempty"`
	Mode         string `json:"mode,omitempty"`
	Attachments  string `json:"attachments,omitempty"`   // ingest.AttachServer, AttachFolder or AttachNone
	Folder       string `json:"folder,omitempty"`        // AttachFolder: the folder on this computer
	FolderShared string `json:"folder_shared,omitempty"` // AttachFolder: the same folder as the page reaches it; empty: Folder
	PST          bool   `json:"pst"`                     // also the data files (.pst) open in Outlook
	Autostart    bool   `json:"autostart"`
	Started      bool   `json:"started"` // the person started the sync: it starts again with the program
	Notice       Notice `json:"notice"`

	// UpdateMinutes is the time between two looks for a new version on the page; 0: the automatic update is off. The
	// settings of a version before 0.3.5 have none: LoadSettings gives them DefaultUpdateMinutes.
	UpdateMinutes int `json:"update_minutes"`

	// the look of the window
	Theme    string `json:"theme,omitempty"`     // "light" or "dark"; empty: as Windows
	TextSize int    `json:"text_size,omitempty"` // 1 to MaxTextSize; 0: DefaultTextSize
}

// The sizes of the text of the window: steps of the buttons A- and A+.
const (
	MaxTextSize     = 7
	DefaultTextSize = 4
)

// The minutes between two looks for a new version (UpdateMinutes): the limit is the one of update.interval_minutes.
const (
	DefaultUpdateMinutes = 10
	MaxUpdateMinutes     = 1440
)

// Notice is the notice of unread mail of the client (0.3.3): the hook of "maillens serve" (hooks.unread_notify), run by
// the client with the Outlook of this computer, against the index on the page. The notice is sent by this computer
// through a mail server of its settings (NoticeByClient), or by the page through its own (NoticeByServer: nothing to fill
// in).
type Notice struct {
	Enabled       bool       `json:"enabled"`
	Via           string     `json:"via,omitempty"`
	To            string     `json:"to,omitempty"`
	AfterMinutes  int        `json:"after_minutes,omitempty"`
	MaxAgeMinutes int        `json:"max_age_minutes,omitempty"`
	BodyChars     int        `json:"body_chars"`
	SMTP          NoticeSMTP `json:"smtp"`
}

// NoticeSMTP is the mail server of a notice that this computer sends (config.SMTP).
type NoticeSMTP struct {
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Security string `json:"security,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"` // protected and base64, like the token; never handed to the window
	From     string `json:"from,omitempty"`
}

// Who sends the notice.
const (
	NoticeByServer = "server" // the page, through its mail server (clients.notices)
	NoticeByClient = "client" // this computer, through the mail server of NoticeSMTP
)

// defaultNotice is the notice before the person filled it in: the numbers of hooks.unread_notify.
func defaultNotice() Notice {
	return Notice{AfterMinutes: 10, MaxAgeMinutes: 60, BodyChars: 300, SMTP: NoticeSMTP{Port: 587, Security: config.SecurityStartTLS}}
}

// Dirs are the folders of the client: Roaming for its settings, Local for its log, its staging folder and the data of
// the window.
type Dirs struct {
	Roaming string
	Local   string
}

// DefaultDirs are %APPDATA%\MailLens and %LOCALAPPDATA%\MailLens.
func DefaultDirs() (Dirs, error) {
	roam, err := os.UserConfigDir()
	if err != nil {
		return Dirs{}, err
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		if local, err = os.UserCacheDir(); err != nil {
			return Dirs{}, err
		}
	}
	return Dirs{Roaming: filepath.Join(roam, "MailLens"), Local: filepath.Join(local, "MailLens")}, nil
}

func (d Dirs) settingsFile() string { return filepath.Join(d.Roaming, "client.json") }

// LoadSettings reads the settings; none yet is no error.
func LoadSettings(d Dirs) (Settings, error) {
	b, err := os.ReadFile(d.settingsFile())
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{PST: true, Notice: defaultNotice(), UpdateMinutes: DefaultUpdateMinutes}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	s := Settings{UpdateMinutes: DefaultUpdateMinutes} // a file without the key keeps it: only a 0 in the file is "off"
	if err := json.Unmarshal(b, &s); err != nil {
		return Settings{}, fmt.Errorf("the settings of the client (%s): %w", d.settingsFile(), err)
	}
	if s.Notice.AfterMinutes == 0 && !s.Notice.Enabled { // settings of 0.3.2, or a notice that was never filled in
		s.Notice = defaultNotice()
	}
	return s, nil
}

// SaveSettings writes the settings, through a file next to them that replaces them, so that a crash leaves the old ones.
func SaveSettings(d Dirs, s Settings) error {
	if err := os.MkdirAll(d.Roaming, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := d.settingsFile() + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, d.settingsFile())
}

// SetToken keeps the token protected in the settings.
func (s *Settings) SetToken(token string) error {
	if token == "" {
		s.Token = ""
		return nil
	}
	b, err := protect([]byte(token))
	if err != nil {
		return fmt.Errorf("protect the sign-in: %w", err)
	}
	s.Token = base64.StdEncoding.EncodeToString(b)
	return nil
}

// PlainToken is the token of the settings, or "" when there is none or it cannot be read here (another computer or account).
func (s Settings) PlainToken() string {
	if s.Token == "" {
		return ""
	}
	b, err := base64.StdEncoding.DecodeString(s.Token)
	if err != nil {
		return ""
	}
	t, err := unprotect(b)
	if err != nil {
		return ""
	}
	return string(t)
}

// smtpPassword is the password of the mail server of the notice, or "" when there is none or it cannot be read here.
func (s Settings) smtpPassword() string {
	if s.Notice.SMTP.Password == "" {
		return ""
	}
	b, err := base64.StdEncoding.DecodeString(s.Notice.SMTP.Password)
	if err != nil {
		return ""
	}
	p, err := unprotect(b)
	if err != nil {
		return ""
	}
	return string(p)
}

// keepsPassword says whether the password that is kept goes on with the mail server of the choice: the same server and the
// same user. A password is never handed to another server than the one it was typed for.
func (s Settings) keepsPassword(n NoticeChoice) bool {
	old := s.Notice.SMTP
	return old.Password != "" && n.User != "" && n.User == old.User && strings.EqualFold(n.Host, old.Host) && s.smtpPassword() != ""
}

// SignedOut forgets the token and who it was, and stops the sync; the choices stay for the next sign-in.
func (s *Settings) SignedOut() {
	s.Token, s.EE, s.Name, s.Email, s.Schema, s.Started = "", "", "", "", "", false
}

// Choices are the choices of the set up as the window sends them.
type Choices struct {
	MailboxName  string       `json:"mailbox_name"`
	Mode         string       `json:"mode"`
	Attachments  string       `json:"attachments"`
	Folder       string       `json:"folder"`
	FolderShared string       `json:"folder_shared"`
	PST          bool         `json:"pst"`
	Autostart    bool         `json:"autostart"`
	Notice       NoticeChoice `json:"notice"`
	// UpdateMinutes is the time between two looks for a new version, 0 for no automatic update; nil leaves it as it is
	// (a request that does not name it must not switch the update off).
	UpdateMinutes *int `json:"update_minutes,omitempty"`
}

// NoticeChoice is the notice of unread mail as the window shows and sends it.
type NoticeChoice struct {
	Enabled       bool   `json:"enabled"`
	Via           string `json:"via"`
	To            string `json:"to"`
	AfterMinutes  int    `json:"after_minutes"`
	MaxAgeMinutes int    `json:"max_age_minutes"`
	BodyChars     int    `json:"body_chars"`
	Host          string `json:"smtp_host"`
	Port          int    `json:"smtp_port"`
	Security      string `json:"smtp_security"`
	User          string `json:"smtp_user"`
	// Password comes from the window only: a new password, or empty to keep the one that is kept (keepsPassword).
	Password string `json:"smtp_password,omitempty"`
	// PasswordSet goes to the window: a password is kept, for the server and the user shown.
	PasswordSet bool   `json:"smtp_password_set"`
	From        string `json:"smtp_from"`
}

func (n *NoticeChoice) normalize() {
	n.Via, n.To, n.Host = strings.TrimSpace(n.Via), strings.TrimSpace(n.To), strings.TrimSpace(n.Host)
	n.Security, n.User, n.From = strings.ToLower(strings.TrimSpace(n.Security)), strings.TrimSpace(n.User), strings.TrimSpace(n.From)
}

// smtp is the mail server of the choice; password is the one it is sent with.
func (n NoticeChoice) smtp(password string) config.SMTP {
	return config.SMTP{Host: n.Host, Port: n.Port, Security: n.Security, User: n.User, Password: password, From: n.From}
}

// check checks the notice when it is switched on (one that is off is kept as it is, like hooks.unread_notify);
// serverNotices says whether the page sends notices of clients.
func (n *NoticeChoice) check(serverNotices bool) error {
	n.normalize()
	if !n.Enabled {
		return nil
	}
	switch {
	case n.Via == NoticeByServer && !serverNotices:
		return coded("no_server_notices", "the page sends no notices: send them from this computer, through a mail server")
	case n.Via != NoticeByServer && n.Via != NoticeByClient:
		return coded("choose_via", "choose who sends the notice")
	case !model.ValidAddress(n.To):
		return coded("notice_to", "give the e-mail address the notice goes to")
	case n.AfterMinutes < 1 || n.AfterMinutes > 720:
		return coded("notice_after", "the minutes a mail stays unread must be between 1 and 720")
	case n.MaxAgeMinutes <= n.AfterMinutes || n.MaxAgeMinutes > 4320:
		return coded("notice_max_age", "the oldest mail to tell about must be more minutes than the wait, and at most 4320 (three days)")
	case n.BodyChars < 0 || n.BodyChars > 2000:
		return coded("notice_body", "the characters of the text of a mail must be between 0 and 2000")
	}
	if n.Via == NoticeByServer {
		return nil
	}
	password := n.Password
	if password == "" && n.PasswordSet {
		password = "kept"
	}
	switch {
	case n.Host == "":
		return coded("smtp_host", "give the mail server (a name or an address, without a port)")
	case n.Port < 1 || n.Port > 65535:
		return coded("smtp_port", "the port of the mail server must be between 1 and 65535")
	case n.Security != config.SecurityStartTLS && n.Security != config.SecurityTLS && n.Security != config.SecurityNone:
		return coded("smtp_security", "choose how the mail server is reached")
	case !model.ValidAddress(n.From):
		return coded("smtp_from", "give the address the notice comes from")
	case n.User != "" && password == "":
		return coded("smtp_login", "give the password of the user of the mail server, or no user")
	}
	if err := n.smtp(password).Check(); err != nil {
		return &CodedError{Code: "smtp_host", Err: err}
	}
	return nil
}

// Check checks the choices; serverKeeps says whether the page keeps attachments of clients, serverNotices whether it sends
// notices of clients.
func (c *Choices) Check(serverKeeps, serverNotices bool) error {
	c.MailboxName, c.Folder, c.FolderShared = strings.TrimSpace(c.MailboxName), strings.TrimSpace(c.Folder), strings.TrimSpace(c.FolderShared)
	if c.Mode != model.MailboxShared && c.Mode != model.MailboxPrivate {
		return coded("choose_mode", "choose who sees the mailbox")
	}
	switch c.Attachments {
	case ingest.AttachServer:
		if !serverKeeps {
			return coded("no_server_attachments", "the page keeps no attachments of clients: choose a folder, or none")
		}
	case ingest.AttachFolder:
		if c.Folder == "" || !filepath.IsAbs(c.Folder) {
			return coded("choose_folder", "choose the folder of the attachments (a whole path, such as D:\\MailLens)")
		}
		if c.FolderShared != "" && !strings.HasPrefix(c.FolderShared, `\\`) {
			return coded("folder_share", "the path for the page must be a share, such as \\\\server\\share\\MailLens")
		}
	case ingest.AttachNone:
	default:
		return coded("choose_attachments", "choose where the attachments are kept")
	}
	if m := c.UpdateMinutes; m != nil && (*m < 0 || *m > MaxUpdateMinutes) {
		return coded("update_minutes", "the minutes between two looks for a new version must be between 1 and 1440, or 0 for no automatic update")
	}
	return c.Notice.check(serverNotices)
}

// textSize is the size of the text of the window, DefaultTextSize when none was chosen.
func (s Settings) textSize() int {
	if s.TextSize < 1 || s.TextSize > MaxTextSize {
		return DefaultTextSize
	}
	return s.TextSize
}

// updateMinutes is the time between two looks for a new version, 0 when the automatic update is off. A number that the
// window would not take (the file was changed by hand) counts as the default.
func (s Settings) updateMinutes() int {
	if s.UpdateMinutes < 0 || s.UpdateMinutes > MaxUpdateMinutes {
		return DefaultUpdateMinutes
	}
	return s.UpdateMinutes
}

// Apply puts the choices into the settings. The password of the mail server is kept protected: a new one replaces it, an
// empty one keeps it for the same server and user, and goes with a change of either.
func (s *Settings) Apply(c Choices) error {
	n := c.Notice
	password := s.Notice.SMTP.Password
	switch {
	case n.User == "":
		password = ""
	case n.Password != "":
		b, err := protect([]byte(n.Password))
		if err != nil {
			return fmt.Errorf("protect the password of the mail server: %w", err)
		}
		password = base64.StdEncoding.EncodeToString(b)
	case !s.keepsPassword(n):
		password = ""
	}
	s.MailboxName, s.Mode, s.Attachments, s.Folder, s.FolderShared, s.PST, s.Autostart = c.MailboxName, c.Mode, c.Attachments, c.Folder, c.FolderShared, c.PST, c.Autostart
	s.Notice = Notice{
		Enabled: n.Enabled, Via: n.Via, To: n.To, AfterMinutes: n.AfterMinutes, MaxAgeMinutes: n.MaxAgeMinutes, BodyChars: n.BodyChars,
		SMTP: NoticeSMTP{Host: n.Host, Port: n.Port, Security: n.Security, User: n.User, Password: password, From: n.From},
	}
	if c.UpdateMinutes != nil {
		s.UpdateMinutes = *c.UpdateMinutes
	}
	return nil
}

// noticeChoice is the notice of the settings as the window shows it: without the password.
func (s Settings) noticeChoice() NoticeChoice {
	n := s.Notice
	return NoticeChoice{
		Enabled: n.Enabled, Via: n.Via, To: n.To, AfterMinutes: n.AfterMinutes, MaxAgeMinutes: n.MaxAgeMinutes, BodyChars: n.BodyChars,
		Host: n.SMTP.Host, Port: n.SMTP.Port, Security: n.SMTP.Security, User: n.SMTP.User, From: n.SMTP.From,
		PasswordSet: n.SMTP.Password != "" && s.smtpPassword() != "",
	}
}

// sharedFolder is the folder of the attachments as the pages reach it.
func (s Settings) sharedFolder() string { return pagesFolder(s.Folder, s.FolderShared) }

// pagesFolder is the folder of the attachments as the pages reach it: the share that was given, or the folder itself when it
// is a share; else none (the pages list the attachments without a download).
func pagesFolder(folder, shared string) string {
	if shared != "" {
		return shared
	}
	if strings.HasPrefix(folder, `\\`) {
		return folder
	}
	return ""
}

// Preset is the address of the page that the people who hand the program out put next to it, in config\client.json:
// {"server": "http://server/maillens"}. It is "" when there is none.
func Preset(exeDir string) string {
	for _, base := range []string{exeDir, filepath.Dir(exeDir)} {
		b, err := os.ReadFile(filepath.Join(base, "config", "client.json"))
		if err != nil {
			continue
		}
		var p struct {
			Server string `json:"server"`
		}
		if json.Unmarshal(b, &p) == nil {
			if s, err := NormalizeServer(p.Server); err == nil {
				return s
			}
		}
	}
	return ""
}
