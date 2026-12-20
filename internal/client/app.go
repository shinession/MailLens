package client

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"maillens/internal/hook"
	"maillens/internal/ingest"
)

// Platform is what the client needs of the operating system (platform_windows.go; tests use a fake).
type Platform interface {
	OpenURL(u string) error
	// PickFolder asks for a folder; "" when the person cancels.
	PickFolder(start string) (string, error)
	SetAutostart(on bool, exe string) error
	DefaultLang() string
	HostName() string
}

// UIControl is the window and the icon of the notification area (window_windows.go).
type UIControl interface {
	Show()
	Hide()
	Quit()
	// Restart starts the program again (after an update) and ends this one.
	Restart()
}

// Options are what the client is started with.
type Options struct {
	Version  string
	Exe      string // the file of the program: for the update and the start with Windows
	Dirs     Dirs
	Preset   string // the address of the page next to the program (config\client.json)
	Open     OpenSource
	Watch    OpenWatcher      // Outlook for the notice of unread mail; nil: no notice
	Down     func(error) bool // the error says that Outlook is not there
	Platform Platform
	Log      *slog.Logger
}

// App is the client: its settings, the page it talks to, the sync and the update, and what the window asks of them.
type App struct {
	opt Options
	log *slog.Logger
	ctx context.Context // the life of the program

	mu        sync.Mutex
	set       Settings
	remote    *Remote
	hello     ingest.Hello
	helloErr  string
	run       *runner
	stopRun   context.CancelFunc
	runDone   chan struct{}
	upd       *updater
	flow      string // the Windows sign-in that waits
	lastError string
	lastCode  string
	ui        UIControl
	applyNow  chan struct{}
	notice    NoticeStatus

	lookNow   chan struct{} // the person asks for a look for a new version
	updateSet chan struct{} // the settings of the update were saved
	// the minute and the first look of the update loop; tests make them shorter
	minute, firstLook time.Duration
}

// NewApp reads the settings and makes the client; Start starts its work.
func NewApp(ctx context.Context, opt Options) (*App, error) {
	set, err := LoadSettings(opt.Dirs)
	if err != nil {
		return nil, err
	}
	if set.Server == "" && opt.Preset != "" {
		set.Server = opt.Preset
	}
	if set.Lang == "" {
		set.Lang = opt.Platform.DefaultLang()
	}
	a := &App{opt: opt, log: opt.Log, ctx: ctx, set: set, applyNow: make(chan struct{}, 1), lookNow: make(chan struct{}, 1),
		updateSet: make(chan struct{}, 1), minute: time.Minute, firstLook: 10 * time.Second}
	if opt.Exe != "" {
		a.upd = newUpdater(opt.Exe, opt.Version, opt.Log)
	}
	if set.Server != "" {
		a.remote = a.newRemote(set.Server)
		a.remote.SetToken(set.PlainToken())
	}
	return a, nil
}

func (a *App) newRemote(server string) *Remote {
	return NewRemote(server, a.opt.Platform.HostName(), a.opt.Version, a.set.Lang)
}

// SetUI gives the client its window.
func (a *App) SetUI(ui UIControl) {
	a.mu.Lock()
	a.ui = ui
	a.mu.Unlock()
}

// Start starts the sync when the person started it before, and the look for updates.
func (a *App) Start() {
	a.mu.Lock()
	start := a.set.Started && a.remote != nil && a.set.PlainToken() != ""
	a.mu.Unlock()
	go a.askHello()
	if start {
		a.startRunner()
	}
	go a.updateLoop()
}

// Stop stops the sync and waits for it (at most half a minute).
func (a *App) Stop() { a.stopRunner(30 * time.Second) }

func (a *App) save() {
	if err := SaveSettings(a.opt.Dirs, a.set); err != nil {
		a.log.Error("the settings of the client cannot be saved", "error", err)
	}
}

// askHello asks the page what it offers, and remembers it.
func (a *App) askHello() error {
	a.mu.Lock()
	r := a.remote
	a.mu.Unlock()
	if r == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	h, err := r.Hello(ctx)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.remote != r {
		return nil
	}
	if err != nil {
		a.helloErr = err.Error()
		return err
	}
	a.hello, a.helloErr = h, ""
	return nil
}

// ---- the sync ------------------------------------------------------------------------------------------------------

func (a *App) startRunner() {
	a.stopRunner(30 * time.Second)
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.remote == nil {
		return
	}
	r := newRunner(a.remote, a.set, filepath.Join(a.opt.Dirs.Local, "staging"), a.opt.Open, a.opt.Down, a.log)
	r.signedOut = a.signedOutByPage
	r.idle = func() {
		if a.upd != nil && a.upd.ready() {
			wake(a.applyNow)
		}
	}
	var nt *hook.Notifier
	a.notice = NoticeStatus{}
	if a.set.Notice.Enabled && a.opt.Watch != nil {
		nt = a.newNotifier(a.remote)
	}
	ctx, cancel := context.WithCancel(a.ctx)
	done := make(chan struct{})
	a.run, a.stopRun, a.runDone = r, cancel, done
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		if nt != nil { // the notice lives with the sync, and starts after its first run
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case <-r.firstRun:
					nt.Run(ctx)
				case <-ctx.Done():
				}
			}()
		}
		r.loop(ctx)
		cancel() // the sync ended by itself (signed out): the notice ends with it
		wg.Wait()
		a.mu.Lock()
		if a.run == r { // the window no longer says that a notice runs
			a.notice = NoticeStatus{}
		}
		a.mu.Unlock()
	}()
}

func (a *App) stopRunner(wait time.Duration) {
	a.mu.Lock()
	cancel, done := a.stopRun, a.runDone
	a.stopRun, a.runDone = nil, nil
	a.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	select {
	case <-done:
	case <-time.After(wait):
		a.log.Warn("the sync did not stop in time")
	}
}

// signedOutByPage is what the runner says when the page no longer takes the token: the person signs in again.
func (a *App) signedOutByPage() {
	a.mu.Lock()
	a.set.SignedOut()
	a.lastError, a.lastCode = ErrSignedOut.Error(), "signed_out"
	if a.remote != nil {
		a.remote.SetToken("")
	}
	a.save()
	ui := a.ui
	a.mu.Unlock()
	a.log.Warn("the page no longer takes the sign-in of this computer: sign in again")
	if ui != nil {
		ui.Show()
	}
}

// ---- the update ----------------------------------------------------------------------------------------------------

// helloMinutes is how often the client asks the page what it offers (whether it keeps attachments, sends notices) when the
// automatic update, which asks the same thing, is off.
const helloMinutes = 60

// wake wakes the one who waits for c; a wake that still waits is enough for both.
func wake(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// updateEvery is the time between two looks for a new version; 0: the automatic update is off.
func (a *App) updateEvery() time.Duration {
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Duration(a.set.updateMinutes()) * a.minute
}

// updateLoop looks for a new version: soon after the start, then every updateEvery after the look before, and when the
// person asks. It is the only one that looks, so that there is one download at a time.
func (a *App) updateLoop() {
	if a.upd == nil {
		return
	}
	var last time.Time // the last look
	said := time.Duration(-1)
	// next says when to wake up again, and logs the setting when it changed
	next := func() time.Duration {
		every := a.updateEvery()
		if every != said {
			said = every
			if every > 0 {
				a.log.Info("the automatic update is on", "every_minutes", int(every/a.minute))
			} else {
				a.log.Info("the automatic update is off: a new version is looked for only when the person asks")
			}
		}
		if every == 0 {
			return helloMinutes * a.minute
		}
		return every
	}
	next()
	t := time.NewTimer(a.firstLook)
	defer t.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
			if a.updateEvery() > 0 {
				a.checkUpdate()
				last = time.Now()
			} else {
				_ = a.askHello() // the window shows why the page does not answer (hello_error)
			}
			t.Reset(next())
		case <-a.lookNow:
			a.log.Info("the person asks for a look for a new version")
			a.checkUpdate()
			last = time.Now()
			t.Reset(next())
		case <-a.updateSet: // another time counts from the last look; switched on, it looks at once
			every := next()
			if a.updateEvery() == 0 {
				last = time.Time{}
				t.Reset(every)
			} else {
				t.Reset(max(0, time.Until(last.Add(every))))
			}
		case <-a.applyNow:
			if a.updateEvery() > 0 { // without the automatic update it waits for the person
				a.applyUpdate()
			}
		}
	}
}

// checkUpdate looks for a new version on the page, and downloads it. With the automatic update it is put in place at the
// next quiet moment, or at once when no sync runs; without it, when the person says so.
func (a *App) checkUpdate() {
	a.upd.looking(true)
	defer a.upd.looking(false)
	err := a.askHello()
	a.mu.Lock()
	r, h, signedIn, running := a.remote, a.hello, a.set.PlainToken() != "", a.run != nil && a.runDone != nil
	a.mu.Unlock()
	if r == nil || !signedIn { // the program is handed out to a signed-in client only
		return
	}
	a.upd.asked(h.Version, err)
	if err != nil || h.Version == "" {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Minute)
	defer cancel()
	a.upd.check(ctx, r, h)
	if a.upd.ready() && !running && a.updateEvery() > 0 {
		a.applyUpdate()
	}
}

// CheckUpdate has the update loop look for a new version now; State says how it goes.
func (a *App) CheckUpdate() error {
	a.mu.Lock()
	signedIn := a.remote != nil && a.set.PlainToken() != ""
	a.mu.Unlock()
	if a.upd == nil || !signedIn {
		return ErrSignedOut
	}
	a.upd.looking(true)
	wake(a.lookNow)
	return nil
}

// applyUpdate stops the sync, puts the new program in place and starts it.
func (a *App) applyUpdate() {
	if a.upd == nil || !a.upd.ready() {
		return
	}
	a.stopRunner(time.Minute)
	if err := a.upd.apply(); err != nil {
		a.log.Error("the update cannot be put in place", "error", err)
		a.mu.Lock()
		start := a.set.Started && a.set.PlainToken() != ""
		a.mu.Unlock()
		if start {
			a.startRunner()
		}
		return
	}
	a.mu.Lock()
	ui := a.ui
	a.mu.Unlock()
	if ui != nil {
		ui.Restart()
	}
}

// ---- what the window asks --------------------------------------------------------------------------------------------

// State is what the window shows.
type State struct {
	Version  string          `json:"version"`
	Lang     string          `json:"lang"`
	Phase    string          `json:"phase"` // server, login, setup, running
	Server   string          `json:"server"`
	Preset   bool            `json:"preset"`
	Hello    *ingest.Hello   `json:"hello,omitempty"`
	HelloErr string          `json:"hello_error,omitempty"`
	Account  map[string]any  `json:"account,omitempty"`
	Settings Choices         `json:"settings"`
	Mailbox  *ingest.Mailbox `json:"mailbox,omitempty"`
	Status   *Status         `json:"status,omitempty"`
	Update   UpdateState     `json:"update"`
	Error    string          `json:"error,omitempty"`
	Code     string          `json:"code,omitempty"`
	SSOWait  bool            `json:"sso_wait,omitempty"`
	Notice   *NoticeStatus   `json:"notice,omitempty"`
	Theme    string          `json:"theme,omitempty"`
	TextSize int             `json:"text_size"`
}

// State says what the window shows.
func (a *App) State() State {
	a.mu.Lock()
	defer a.mu.Unlock()
	minutes := a.set.updateMinutes()
	s := State{
		Version: a.opt.Version, Lang: a.set.Lang, Server: a.set.Server, Preset: a.opt.Preset != "" && a.set.Server == a.opt.Preset,
		HelloErr: a.helloErr, Error: a.lastError, Code: a.lastCode, SSOWait: a.flow != "",
		Settings: Choices{MailboxName: a.set.MailboxName, Mode: a.set.Mode, Attachments: a.set.Attachments, Folder: a.set.Folder,
			FolderShared: a.set.FolderShared, PST: a.set.PST, Autostart: a.set.Autostart, Notice: a.set.noticeChoice(),
			UpdateMinutes: &minutes},
		Theme: a.set.Theme, TextSize: a.set.textSize(),
	}
	if a.hello.API != 0 {
		h := a.hello
		s.Hello = &h
	}
	if a.upd != nil {
		s.Update = a.upd.State()
		s.Update.Auto = minutes > 0
	}
	signedIn := a.set.PlainToken() != ""
	switch {
	case a.set.Server == "":
		s.Phase = "server"
	case !signedIn:
		s.Phase = "login"
	case !a.set.Started:
		s.Phase = "setup"
	default:
		s.Phase = "running"
	}
	if signedIn {
		s.Account = map[string]any{"ee": a.set.EE, "name": a.set.Name, "email": a.set.Email}
	}
	if a.run != nil {
		st, box := a.run.Status()
		s.Status = &st
		if box.Exists {
			s.Mailbox = &box
		}
		if a.notice.On {
			n := a.notice
			s.Notice = &n
		}
	}
	return s
}

func (a *App) fail(err error) error {
	a.mu.Lock()
	a.lastError, a.lastCode = err.Error(), errorCode(err)
	a.mu.Unlock()
	return err
}

func (a *App) clearError() {
	a.mu.Lock()
	a.lastError, a.lastCode = "", ""
	a.mu.Unlock()
}

// SetLang switches the language of the window and of the texts of the page.
func (a *App) SetLang(lang string) {
	if lang != "en" && lang != "zh" {
		return
	}
	a.mu.Lock()
	a.set.Lang = lang
	if a.remote != nil {
		a.remote.lang = lang
	}
	a.save()
	a.mu.Unlock()
}

// SetLook keeps the look of the window: the theme ("light", "dark", or "" as Windows) and the size of the text (1 to
// MaxTextSize). A value that is not one of them leaves that part as it is.
func (a *App) SetLook(theme string, size int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if theme == "light" || theme == "dark" || theme == "system" {
		a.set.Theme = strings.TrimPrefix(theme, "system")
	}
	if size >= 1 && size <= MaxTextSize {
		a.set.TextSize = size
	}
	a.save()
}

// Look is the look of the window as the settings keep it, for the page before its script runs.
func (a *App) Look() (theme string, size int, lang string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.set.Theme, a.set.textSize(), a.set.Lang
}

// SetServer takes the address of a page: it must answer as a page of MailLens that accepts clients.
func (a *App) SetServer(addr string) error {
	server, err := NormalizeServer(addr)
	if err != nil {
		return a.fail(err)
	}
	r := a.newRemote(server)
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	h, err := r.Hello(ctx)
	if err != nil {
		return a.fail(&CodedError{Code: "no_page", Err: fmt.Errorf("%s does not answer as a MailLens page: %w", server, err)})
	}
	if !h.Clients {
		return a.fail(coded("clients_off", "the page "+server+" accepts no clients: ask its administrator"))
	}
	a.stopRunner(30 * time.Second)
	a.mu.Lock()
	if a.set.Server != server {
		a.set.SignedOut()
	}
	a.set.Server, a.remote, a.hello, a.helloErr, a.lastError, a.lastCode = server, r, h, "", "", ""
	a.remote.SetToken(a.set.PlainToken())
	a.save()
	a.mu.Unlock()
	return nil
}

func (a *App) remoteOrErr() (*Remote, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.remote == nil {
		return nil, coded("no_server", "give the address of the page first")
	}
	return a.remote, nil
}

// SignIn signs in with an account and a password.
func (a *App) SignIn(user, password string) error {
	r, err := a.remoteOrErr()
	if err != nil {
		return a.fail(err)
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	if err := r.SignIn(ctx, strings.TrimSpace(user), password); err != nil {
		return a.fail(err)
	}
	return a.afterSignIn(ctx, r)
}

// afterSignIn trades the session for a token and keeps it.
func (a *App) afterSignIn(ctx context.Context, r *Remote) error {
	tok, err := r.Token(ctx)
	if err != nil {
		return a.fail(err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.set.SetToken(tok.Token); err != nil {
		a.lastError, a.lastCode = err.Error(), errorCode(err)
		return err
	}
	a.set.EE, a.set.Name, a.set.Email, a.set.Schema = tok.EE, tok.Name, tok.Email, tok.Schema
	if a.set.MailboxName == "" {
		a.set.MailboxName = tok.Name
	}
	a.lastError, a.lastCode, a.flow = "", "", ""
	a.save()
	a.log.Info("signed in to the page", "ee", tok.EE, "server", r.base)
	return nil
}

// SSOStart starts the Windows sign-in in the browser of the person.
func (a *App) SSOStart() error {
	r, err := a.remoteOrErr()
	if err != nil {
		return a.fail(err)
	}
	ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
	defer cancel()
	flow, u, err := r.SSOStart(ctx)
	if err != nil {
		return a.fail(err)
	}
	if err := a.opt.Platform.OpenURL(u); err != nil {
		return a.fail(&CodedError{Code: "browser", Err: fmt.Errorf("the browser cannot be opened: %w", err)})
	}
	a.mu.Lock()
	a.flow, a.lastError, a.lastCode = flow, "", ""
	a.mu.Unlock()
	return nil
}

// SSOPoll says how the Windows sign-in goes: pending, ok, or why it failed.
func (a *App) SSOPoll() (string, error) {
	a.mu.Lock()
	r, flow := a.remote, a.flow
	a.mu.Unlock()
	if r == nil || flow == "" {
		return "none", nil
	}
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	defer cancel()
	status, err := r.SSOPoll(ctx, flow)
	if err != nil {
		return "", a.fail(err)
	}
	switch status {
	case "pending":
		return status, nil
	case "ok":
		return status, a.afterSignIn(ctx, r)
	}
	a.mu.Lock()
	a.flow = ""
	a.mu.Unlock()
	return status, nil
}

// SSOCancel forgets the Windows sign-in that waits.
func (a *App) SSOCancel() {
	a.mu.Lock()
	a.flow = ""
	a.mu.Unlock()
}

// OutlookInfo lists the stores of the Outlook of this computer and the name of its mailbox, for the set up.
func (a *App) OutlookInfo() (map[string]any, error) {
	src, err := a.opt.Open([]string{"mailbox", "pst"}, a.log)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	stores, err := src.Stores(ctx)
	if err != nil {
		return nil, err
	}
	name, psts := "", []string{}
	for _, st := range stores {
		if st.Kind == "mailbox" && name == "" {
			name = st.DisplayName
		} else if st.Kind != "mailbox" {
			psts = append(psts, st.DisplayName)
		}
	}
	return map[string]any{"mailbox": name, "data_files": psts}, nil
}

// StartSync takes the choices of the set up, sets the mailbox up on the page and starts the sync.
func (a *App) StartSync(c Choices) error {
	r, err := a.remoteOrErr()
	if err != nil {
		return a.fail(err)
	}
	a.mu.Lock()
	keeps, notices := a.hello.Server, a.hello.Notices
	c.Notice.PasswordSet = a.set.keepsPassword(c.Notice) // what the window says about it does not count
	a.mu.Unlock()
	if err := c.Check(keeps, notices); err != nil {
		return a.fail(err)
	}
	if c.Attachments == ingest.AttachFolder {
		if err := os.MkdirAll(c.Folder, 0o700); err != nil {
			return a.fail(&CodedError{Code: "folder_make", Err: fmt.Errorf("the folder of the attachments cannot be made: %w", err)})
		}
	}
	req := ingest.MailboxRequest{Name: c.MailboxName, Mode: c.Mode, Attachments: c.Attachments}
	if c.Attachments == ingest.AttachFolder {
		req.Folder = pagesFolder(c.Folder, c.FolderShared)
	}
	ctx, cancel := context.WithTimeout(a.ctx, time.Minute)
	defer cancel()
	if _, err := r.SetupMailbox(ctx, req); err != nil {
		if errors.Is(err, ErrSignedOut) {
			a.signedOutByPage()
		}
		return a.fail(err)
	}
	if err := a.opt.Platform.SetAutostart(c.Autostart, a.opt.Exe); err != nil {
		a.log.Warn("the start with Windows cannot be set", "error", err)
	}
	a.mu.Lock()
	if err := a.set.Apply(c); err != nil {
		a.mu.Unlock()
		return a.fail(err)
	}
	a.set.Started, a.lastError, a.lastCode = true, "", ""
	a.save()
	a.mu.Unlock()
	wake(a.updateSet)
	a.startRunner()
	a.log.Info("the sync was started", "mode", c.Mode, "attachments", c.Attachments, "pst", c.PST, "autostart", c.Autostart,
		"notice", c.Notice.Enabled, "notice_via", c.Notice.Via)
	return nil
}

// SyncNow starts a run now.
func (a *App) SyncNow() {
	a.mu.Lock()
	r := a.run
	a.mu.Unlock()
	if r != nil {
		r.Kick()
	}
}

// SignOut ends the sign-in of this computer on the page and stops the sync. The choices stay.
func (a *App) SignOut() {
	a.stopRunner(30 * time.Second)
	a.mu.Lock()
	r := a.remote
	a.mu.Unlock()
	if r != nil && r.bearer() != "" {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		if err := r.Revoke(ctx); err != nil {
			a.log.Warn("the sign-in could not be ended on the page", "error", err)
		}
		cancel()
		r.SetToken("")
	}
	if err := a.opt.Platform.SetAutostart(false, a.opt.Exe); err != nil {
		a.log.Warn("the start with Windows cannot be switched off", "error", err)
	}
	a.mu.Lock()
	a.set.SignedOut()
	a.set.Autostart, a.run, a.lastError, a.lastCode = false, nil, "", ""
	a.save()
	a.mu.Unlock()
	a.log.Info("signed out")
}

// PickFolder asks for the folder of the attachments.
func (a *App) PickFolder() (string, error) {
	a.mu.Lock()
	start := a.set.Folder
	a.mu.Unlock()
	return a.opt.Platform.PickFolder(start)
}

// OpenPage opens the search page in the browser.
func (a *App) OpenPage() error {
	a.mu.Lock()
	server := a.set.Server
	a.mu.Unlock()
	if server == "" {
		return errors.New("no page yet")
	}
	return a.opt.Platform.OpenURL(server + "/")
}

// Running says whether the sync runs, for the icon of the notification area.
func (a *App) Running() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.run != nil && a.runDone != nil
}
