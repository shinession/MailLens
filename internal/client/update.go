package client

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"maillens/internal/ingest"
)

// The client follows the program of its page: when the page runs a newer version, the client downloads the program of
// the page (GET program), checks it (its SHA-256, and that it runs and says the version the page says), puts it next to
// itself as <name>.next.exe, and swaps the two between two runs of the sync: the running file is renamed to <name>.old
// (Windows lets a running program be renamed, not overwritten) and the new one takes its name. The program then starts
// again. A folder of the program that cannot be written (Program Files) leaves the update to the person.
//
// The client looks for a new version every Settings.UpdateMinutes, and when the person asks for it (App.CheckUpdate). With
// 0 minutes nothing happens by itself: a new program that the person had looked for waits until they say "restart now".
//
// The program comes from the page the client signed in to, over the same connection as everything else: the client
// trusts its page, as a browser trusts the page it shows.

// UpdateState says how the update stands, for the window.
type UpdateState struct {
	Available string `json:"available,omitempty"` // the version of the page, newer than this program
	Ready     bool   `json:"ready,omitempty"`     // downloaded and checked: it is put in place at the next quiet moment
	Error     string `json:"error,omitempty"`

	Auto     bool      `json:"auto"`               // the client looks for updates and puts them in place by itself
	Checking bool      `json:"checking,omitempty"` // it is looking, or downloading, now
	Checked  time.Time `json:"checked,omitzero"`   // when it last looked
	Page     string    `json:"page,omitempty"`     // the version of the page then
	// why the page could not be asked then, and the code of it for the window
	CheckError string `json:"check_error,omitempty"`
	CheckCode  string `json:"check_code,omitempty"`
}

type updater struct {
	exe     string // the file of this program
	version string
	log     *slog.Logger

	// verify runs a program and returns what it says to "version" (exec, but tests replace it)
	verify func(ctx context.Context, path string) (string, error)

	mu    sync.Mutex
	state UpdateState
	next  string // the checked new program, ready to be put in place
	// problem is the last one that was logged: the same one is not logged again at every look
	problem string
}

func newUpdater(exe, version string, log *slog.Logger) *updater {
	u := &updater{exe: exe, version: version, log: log, verify: func(ctx context.Context, path string) (string, error) {
		out, err := exec.CommandContext(ctx, path, "version").Output()
		return strings.TrimSpace(string(out)), err
	}}
	// what an earlier update left behind: the old program, and a download that was not finished
	_ = os.Remove(exe + ".old")
	_ = os.Remove(u.nextPath())
	return u
}

func (u *updater) nextPath() string {
	return strings.TrimSuffix(u.exe, filepath.Ext(u.exe)) + ".next.exe"
}

// State says how the update stands.
func (u *updater) State() UpdateState {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state
}

// looking says that a look for a new version begins or ended, for the window.
func (u *updater) looking(on bool) {
	u.mu.Lock()
	u.state.Checking = on
	u.mu.Unlock()
}

// asked keeps what came of asking the page for its version.
func (u *updater) asked(page string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.state.Checked, u.state.Page, u.state.CheckError, u.state.CheckCode = time.Now(), page, "", ""
	if err != nil {
		u.state.Page, u.state.CheckError, u.state.CheckCode = "", shortText(err), errorCode(err)
		u.note("the page cannot be asked for its version", err)
	}
}

// note logs a problem when it begins and when its text changes; nil ends it. The caller holds u.mu.
func (u *updater) note(what string, err error, args ...any) {
	if err == nil {
		u.problem = ""
		return
	}
	if t := what + shortText(err); t != u.problem {
		u.problem = t
		u.log.Warn(what, append(args, "error", err)...)
	}
}

// newer reports whether version a is newer than b (both a.b.c; anything that is not one is never newer).
func newer(a, b string) bool {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// check downloads and checks the program of the page when the page is newer. An update that is ready already is kept while
// the page still runs that version; without the automatic update it may wait for days, and the page go on meanwhile.
func (u *updater) check(ctx context.Context, r *Remote, h ingest.Hello) {
	u.mu.Lock()
	if u.state.Ready && u.state.Available == h.Version {
		u.mu.Unlock()
		return
	}
	if u.next != "" {
		_ = os.Remove(u.next)
	}
	u.next, u.state.Available, u.state.Ready, u.state.Error = "", "", false, ""
	if !newer(h.Version, u.version) {
		u.note("", nil)
		u.mu.Unlock()
		return
	}
	u.state.Available = h.Version
	u.mu.Unlock()
	next, err := u.download(ctx, r, h.Version)
	u.mu.Lock()
	defer u.mu.Unlock()
	if err != nil {
		u.state.Error = err.Error()
		u.note("the program of the page cannot be downloaded: this program stays as it is", err, "version", h.Version)
		return
	}
	u.note("", nil)
	u.next, u.state.Ready = next, true
	u.log.Info("the program of the page is downloaded and checked", "version", h.Version)
}

func (u *updater) download(ctx context.Context, r *Remote, want string) (string, error) {
	next := u.nextPath()
	f, err := os.OpenFile(next, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return "", fmt.Errorf("the folder of the program cannot be written (%s): update it by hand", filepath.Dir(u.exe))
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(next)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.base+strings.TrimSuffix(ingest.Path, "/")+"/program", nil)
	if err != nil {
		return "", err
	}
	r.headers(req)
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := r.hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("the page cannot be reached: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", answer(resp, nil)
	}
	if v := resp.Header.Get(ingest.VersionHeader); v != want {
		return "", fmt.Errorf("the page offers version %q, not %q", v, want)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), resp.Body)
	if err != nil {
		return "", fmt.Errorf("download the program: %w", err)
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return "", errors.New("the download of the program was cut off")
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, resp.Header.Get(ingest.SHA256Header)) {
		return "", errors.New("the program that came is not the one the page announced (SHA-256)")
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	// it must run, and be the version the page said (a scanner of viruses may take a while with a new program)
	vctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	got, err := u.verify(vctx, next)
	if err != nil {
		return "", fmt.Errorf("the new program does not run: %w", err)
	}
	if got != "maillens "+want {
		return "", fmt.Errorf("the new program says %q, not version %s", got, want)
	}
	ok = true
	return next, nil
}

// apply puts the checked new program in place of this one. The caller starts the program again.
func (u *updater) apply() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.state.Ready || u.next == "" {
		return errors.New("no update is ready")
	}
	old := u.exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(u.exe, old); err != nil {
		u.state.Ready, u.state.Error = false, "the program cannot be replaced: "+err.Error()
		return err
	}
	if err := os.Rename(u.next, u.exe); err != nil {
		_ = os.Rename(old, u.exe) // the old program stays
		u.state.Ready, u.state.Error = false, "the program cannot be replaced: "+err.Error()
		return err
	}
	u.log.Info("the program was updated: it starts again", "from", u.version, "to", u.state.Available)
	u.next, u.state.Ready = "", false // the file took the name of the program: it is no download any more
	return nil
}

// ready says whether an update waits to be put in place.
func (u *updater) ready() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state.Ready
}
