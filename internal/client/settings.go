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
		return Settings{PST: true}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return Settings{}, fmt.Errorf("the settings of the client (%s): %w", d.settingsFile(), err)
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

// SignedOut forgets the token and who it was, and stops the sync; the choices stay for the next sign-in.
func (s *Settings) SignedOut() {
	s.Token, s.EE, s.Name, s.Email, s.Schema, s.Started = "", "", "", "", "", false
}

// Choices are the choices of the set up as the window sends them.
type Choices struct {
	MailboxName  string `json:"mailbox_name"`
	Mode         string `json:"mode"`
	Attachments  string `json:"attachments"`
	Folder       string `json:"folder"`
	FolderShared string `json:"folder_shared"`
	PST          bool   `json:"pst"`
	Autostart    bool   `json:"autostart"`
}

// Check checks the choices; serverKeeps says whether the page keeps attachments of clients.
func (c *Choices) Check(serverKeeps bool) error {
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
	return nil
}

// Apply puts the choices into the settings.
func (s *Settings) Apply(c Choices) {
	s.MailboxName, s.Mode, s.Attachments, s.Folder, s.FolderShared, s.PST, s.Autostart = c.MailboxName, c.Mode, c.Attachments, c.Folder, c.FolderShared, c.PST, c.Autostart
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
