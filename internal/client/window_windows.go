package client

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

// The window of the client is a window of WebView2 (the engine of Edge that Windows 11 has) that shows the page of the
// client (ui.go); without WebView2 the page opens in the browser instead. An icon in the notification area stays while
// the client runs: closing the window leaves the sync running, the menu of the icon opens the window again or quits.
// One client runs per person: a second start shows the window of the first.

var (
	user32                  = windows.NewLazySystemDLL("user32.dll")
	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procFindWindowW         = user32.NewProc("FindWindowW")
	procCreatePopupMenu     = user32.NewProc("CreatePopupMenu")
	procAppendMenuW         = user32.NewProc("AppendMenuW")
	procTrackPopupMenu      = user32.NewProc("TrackPopupMenu")
	procDestroyMenu         = user32.NewProc("DestroyMenu")
	procGetCursorPos        = user32.NewProc("GetCursorPos")
	procLoadImageW          = user32.NewProc("LoadImageW")
	procGetSystemMetrics    = user32.NewProc("GetSystemMetrics")
	procRegisterWindowMsg   = user32.NewProc("RegisterWindowMessageW")
	procShellNotifyIconW    = shell32.NewProc("Shell_NotifyIconW")
)

const (
	trayClass = "MailLensClientTray"

	wmClose       = 0x0010
	wmDestroy     = 0x0002
	wmCommand     = 0x0111
	wmNull        = 0x0000
	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B
	wmApp         = 0x8000
	msgTray       = wmApp + 1 // the icon of the notification area says something
	msgShow       = wmApp + 2 // show the window (also from a second start)
	msgHide       = wmApp + 3 // close the window, the client goes on
	msgQuit       = wmApp + 4 // end the client

	nimAdd    = 0
	nimModify = 1
	nimDelete = 2
	nifMsg    = 0x1
	nifIcon   = 0x2
	nifTip    = 0x4
	nifInfo   = 0x10

	cmdOpen = 1
	cmdSync = 2
	cmdPage = 3
	cmdQuit = 4
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type winMsg struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
	Private uint32
}

type notifyIconData struct {
	Size        uint32
	HWnd        uintptr
	ID          uint32
	Flags       uint32
	CallbackMsg uint32
	Icon        windows.Handle
	Tip         [128]uint16
	State       uint32
	StateMask   uint32
	Info        [256]uint16
	Version     uint32
	InfoTitle   [64]uint16
	InfoFlags   uint32
	GUID        windows.GUID
	BalloonIcon windows.Handle
}

// winUI is the window and the icon. Its methods may be called from any goroutine; the work is done on the thread of the
// window, through messages to the icon's window.
type winUI struct {
	app     *App
	ui      *UI
	dataDir string
	log     *slog.Logger

	tray          uintptr // the hidden window of the icon
	icon          windows.Handle
	taskbar       uint32 // the message Explorer sends when it starts again (the icon must be added again)
	wv            webview2.WebView
	wvHwnd        uintptr
	wantShow      bool
	quitting      bool
	toldHidden    bool
	ready         chan struct{}
	mu            sync.Mutex
	restartWanted bool
	hiddenNow     bool
}

func (w *winUI) post(msg uint32) {
	<-w.ready
	procPostMessageW.Call(w.tray, uintptr(msg), 0, 0)
}

func (w *winUI) Show() { w.post(msgShow) }
func (w *winUI) Hide() { w.post(msgHide) }
func (w *winUI) Quit() { w.post(msgQuit) }
func (w *winUI) Restart() {
	w.mu.Lock()
	w.restartWanted = true
	w.mu.Unlock()
	w.post(msgQuit)
}

// wantsRestart says whether the client ends to start again (an update), and whether its window was closed then.
func (w *winUI) wantsRestart() (restart, hidden bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.restartWanted, w.hiddenNow
}

// run is the thread of the window: it returns when the client quits.
func (w *winUI) run(hidden bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := w.makeTray(); err != nil {
		w.log.Error("the icon of the notification area cannot be made: the window is the only way in", "error", err)
	}
	close(w.ready)
	w.wantShow = !hidden
	if w.tray == 0 {
		w.wantShow = true
	}
	var m winMsg
	for !w.quitting {
		if w.wantShow {
			w.wantShow = false
			w.openWindow()
			if w.tray == 0 {
				break // no icon: closing the window ends the client
			}
			continue
		}
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	w.removeTray()
}

func (w *winUI) makeTray() error {
	var inst windows.Handle
	if err := windows.GetModuleHandleEx(0, nil, &inst); err != nil {
		return err
	}
	cls, _ := windows.UTF16PtrFromString(trayClass)
	wc := wndClassEx{WndProc: windows.NewCallback(w.wndProc), Instance: inst, ClassName: cls}
	wc.Size = uint32(unsafe.Sizeof(wc))
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	title, _ := windows.UTF16PtrFromString("MailLens")
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), 0, 0, 0, 0, 0, 0, 0, uintptr(inst), 0)
	if hwnd == 0 {
		return err
	}
	w.tray = hwnd
	tb, _ := windows.UTF16PtrFromString("TaskbarCreated")
	r, _, _ := procRegisterWindowMsg.Call(uintptr(unsafe.Pointer(tb)))
	w.taskbar = uint32(r)
	cx, _, _ := procGetSystemMetrics.Call(49) // SM_CXSMICON
	cy, _, _ := procGetSystemMetrics.Call(50)
	ic, _, _ := procLoadImageW.Call(uintptr(inst), 1, 1, cx, cy, 0) // the icon of the program (resource 1), IMAGE_ICON
	if ic == 0 {
		ic, _, _ = procLoadImageW.Call(0, 32512, 1, cx, cy, 0x8000) // IDI_APPLICATION, LR_SHARED
	}
	w.icon = windows.Handle(ic)
	return w.addIcon()
}

func (w *winUI) iconData() notifyIconData {
	d := notifyIconData{HWnd: w.tray, ID: 1, Flags: nifMsg | nifIcon | nifTip, CallbackMsg: msgTray, Icon: w.icon}
	d.Size = uint32(unsafe.Sizeof(d))
	copy(d.Tip[:], windows.StringToUTF16("MailLens"))
	return d
}

func (w *winUI) addIcon() error {
	d := w.iconData()
	if r, _, err := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&d))); r == 0 {
		return err
	}
	return nil
}

// balloon shows a short note at the icon.
func (w *winUI) balloon(title, text string) {
	if w.tray == 0 {
		return
	}
	d := w.iconData()
	d.Flags |= nifInfo
	copy(d.InfoTitle[:63], windows.StringToUTF16(title))
	copy(d.Info[:255], windows.StringToUTF16(text))
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&d)))
}

func (w *winUI) removeTray() {
	if w.tray == 0 {
		return
	}
	d := w.iconData()
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&d)))
	procDestroyWindow.Call(w.tray)
	w.tray = 0
}

func (w *winUI) wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	switch uint32(msg) {
	case msgTray:
		switch uint32(lp) {
		case wmLButtonUp, wmLButtonDbl:
			w.show()
		case wmRButtonUp, wmContextMenu:
			w.menu()
		}
		return 0
	case msgShow:
		w.show()
		return 0
	case msgHide:
		if w.wv != nil {
			w.wv.Destroy()
		}
		return 0
	case msgQuit:
		w.quitting = true
		w.mu.Lock()
		w.hiddenNow = w.wv == nil
		w.mu.Unlock()
		if w.wv != nil {
			w.wv.Destroy()
		} else {
			procPostQuitMessage.Call(0)
		}
		return 0
	case wmCommand:
		switch wp & 0xffff {
		case cmdOpen:
			w.show()
		case cmdSync:
			w.app.SyncNow()
		case cmdPage:
			_ = w.app.OpenPage()
		case cmdQuit:
			w.quitting = true
			if w.wv != nil {
				w.wv.Destroy()
			} else {
				procPostQuitMessage.Call(0)
			}
		}
		return 0
	}
	if w.taskbar != 0 && uint32(msg) == w.taskbar {
		_ = w.addIcon()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

// show brings the window up, or makes it.
func (w *winUI) show() {
	if w.wv != nil {
		procShowWindow.Call(w.wvHwnd, 9) // SW_RESTORE
		procSetForegroundWindow.Call(w.wvHwnd)
		return
	}
	w.wantShow = true
	procPostMessageW.Call(w.tray, wmNull, 0, 0) // wake the loop up, which then opens the window
}

func (w *winUI) menu() {
	zh := w.app.State().Lang == "zh"
	label := func(en, cn string) *uint16 {
		if zh {
			p, _ := windows.UTF16PtrFromString(cn)
			return p
		}
		p, _ := windows.UTF16PtrFromString(en)
		return p
	}
	m, _, _ := procCreatePopupMenu.Call()
	if m == 0 {
		return
	}
	defer procDestroyMenu.Call(m)
	procAppendMenuW.Call(m, 0, cmdOpen, uintptr(unsafe.Pointer(label("Open MailLens", "打开 MailLens"))))
	if w.app.Running() {
		procAppendMenuW.Call(m, 0, cmdSync, uintptr(unsafe.Pointer(label("Sync now", "立即同步"))))
	}
	procAppendMenuW.Call(m, 0, cmdPage, uintptr(unsafe.Pointer(label("Open the page", "打开网页"))))
	procAppendMenuW.Call(m, 0x800, 0, 0) // a line
	procAppendMenuW.Call(m, 0, cmdQuit, uintptr(unsafe.Pointer(label("Quit", "退出"))))
	var pt struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(w.tray)
	procTrackPopupMenu.Call(m, 0x0002, uintptr(pt.X), uintptr(pt.Y), 0, w.tray, 0) // TPM_RIGHTBUTTON; the choice comes as WM_COMMAND
	procPostMessageW.Call(w.tray, wmNull, 0, 0)
}

// openWindow shows the window and returns when it is closed.
func (w *winUI) openWindow() {
	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath: filepath.Join(w.dataDir, "WebView2"), AutoFocus: true,
		WindowOptions: webview2.WindowOptions{Title: "MailLens", Width: 760, Height: 820, IconId: 1, Center: true},
	})
	if wv == nil {
		w.log.Warn("WebView2 is not there: the page of the client opens in the browser")
		if err := (WindowsPlatform{}).OpenURL(w.ui.StartURL()); err != nil {
			w.log.Error("the browser cannot be opened", "error", err)
		}
		return
	}
	w.mu.Lock()
	w.wv, w.wvHwnd = wv, uintptr(wv.Window())
	w.mu.Unlock()
	wv.Navigate(w.ui.StartURL())
	wv.Run()
	w.mu.Lock()
	w.wv, w.wvHwnd = nil, 0
	w.mu.Unlock()
	if !w.quitting && !w.toldHidden && w.app.Running() {
		w.toldHidden = true
		if w.app.State().Lang == "zh" {
			w.balloon("MailLens", "MailLens 在这里继续同步。右键点这个图标可以打开或退出。")
		} else {
			w.balloon("MailLens", "MailLens goes on syncing here. Right-click the icon to open it or to quit.")
		}
	}
}

// owner is the window of the client, for the dialogs that belong to it.
func (w *winUI) owner() uintptr {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.wvHwnd
}

// singleInstance makes this the only client of the person on this computer (per folder of settings). When another one
// runs, it shows that one's window and returns false; with wait (a start after an update) it waits for the other to end.
func singleInstance(dirs Dirs, wait bool) (release func(), first bool) {
	sum := sha256.Sum256([]byte(strings.ToLower(dirs.Roaming)))
	name, _ := windows.UTF16PtrFromString(`Local\MailLens.Client.` + hex.EncodeToString(sum[:8]))
	deadline := time.Now().Add(time.Minute)
	for {
		h, err := windows.CreateMutex(nil, false, name)
		if err == nil {
			return func() { windows.CloseHandle(h) }, true
		}
		if h != 0 {
			windows.CloseHandle(h)
		}
		if !wait || time.Now().After(deadline) {
			cls, _ := windows.UTF16PtrFromString(trayClass)
			if hwnd, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(cls)), 0); hwnd != 0 {
				procPostMessageW.Call(hwnd, msgShow, 0, 0)
			}
			return nil, false
		}
		time.Sleep(500 * time.Millisecond)
	}
}
