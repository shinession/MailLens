package client

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"maillens/internal/source"
	"maillens/internal/source/outlook"
)

// DefaultOpen opens the Outlook of this computer; a build with the tag e2efake replaces it (source_e2efake.go).
var DefaultOpen OpenSource = func(stores []string, log *slog.Logger) (source.Source, error) {
	return outlook.Open(outlook.Options{Stores: stores}, log)
}

// DefaultWatch connects to the Outlook of this computer for a check of the notice of unread mail: only the primary mailbox,
// and never by starting Outlook; a build with the tag e2efake replaces it (source_e2efake.go).
var DefaultWatch OpenWatcher = func(log *slog.Logger) (source.Watcher, error) {
	src, err := outlook.Open(outlook.Options{Stores: []string{"mailbox"}}, log)
	if err != nil {
		return nil, err
	}
	return src, nil
}

// OutlookDown says that an error means that Outlook is not there (not running, or at another privilege level).
func OutlookDown(err error) bool { return errors.Is(err, outlook.ErrUnavailable) }

// WindowsPlatform is the platform of the client on Windows.
type WindowsPlatform struct {
	// Owner is the window that a dialog belongs to (the window of the client), 0 for none.
	Owner func() uintptr
}

var (
	shell32                = windows.NewLazySystemDLL("shell32.dll")
	ole32                  = windows.NewLazySystemDLL("ole32.dll")
	kernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procSHBrowseForFolderW = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDL   = shell32.NewProc("SHGetPathFromIDListW")
	procCoTaskMemFree      = ole32.NewProc("CoTaskMemFree")
	procGetUserUILanguage  = kernel32.NewProc("GetUserDefaultUILanguage")
	procGetConsoleProcs    = kernel32.NewProc("GetConsoleProcessList")
	procFreeConsole        = kernel32.NewProc("FreeConsole")
)

// OpenURL opens an address of the web in the browser of the person.
func (WindowsPlatform) OpenURL(u string) error {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") {
		return fmt.Errorf("%q is not an address of the web", u)
	}
	verb, _ := windows.UTF16PtrFromString("open")
	target, _ := windows.UTF16PtrFromString(u)
	return windows.ShellExecute(0, verb, target, nil, nil, windows.SW_SHOWNORMAL)
}

type browseInfo struct {
	Owner       uintptr
	Root        uintptr
	DisplayName *uint16
	Title       *uint16
	Flags       uint32
	Callback    uintptr
	LParam      uintptr
	Image       int32
}

// PickFolder shows the dialog of Windows that chooses a folder.
func (p WindowsPlatform) PickFolder(_ string) (string, error) {
	type answer struct {
		path string
		err  error
	}
	ch := make(chan answer, 1)
	go func() { // the dialog wants a thread of its own with COM for a window
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil {
			ch <- answer{err: err}
			return
		}
		defer windows.CoUninitialize()
		name := make([]uint16, windows.MAX_PATH)
		title, _ := windows.UTF16PtrFromString("MailLens")
		bi := browseInfo{DisplayName: &name[0], Title: title, Flags: 0x0001 | 0x0040 | 0x0010} // only folders, the new look, a field to type in
		if p.Owner != nil {
			bi.Owner = p.Owner()
		}
		pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
		if pidl == 0 {
			ch <- answer{} // cancelled
			return
		}
		defer procCoTaskMemFree.Call(pidl)
		buf := make([]uint16, 32768)
		if ok, _, _ := procSHGetPathFromIDL.Call(pidl, uintptr(unsafe.Pointer(&buf[0]))); ok == 0 {
			ch <- answer{err: errors.New("the folder that was chosen is no folder of the disk")}
			return
		}
		ch <- answer{path: windows.UTF16ToString(buf)}
	}()
	a := <-ch
	return a.path, a.err
}

const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// autostartName is the name of the entry of the start with Windows (a test build uses another one).
var autostartName = "MailLens"

// SetAutostart starts the client (hidden, in the notification area) when the person signs in to Windows, or not.
func (WindowsPlatform) SetAutostart(on bool, exe string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(autostartName); err != nil && !errors.Is(err, registry.ErrNotExist) && !errors.Is(err, syscall.ERROR_FILE_NOT_FOUND) {
			return err
		}
		return nil
	}
	if exe == "" {
		return errors.New("the file of the program is not known")
	}
	return k.SetStringValue(autostartName, `"`+exe+`" client -hidden`)
}

// DefaultLang is Chinese when Windows speaks Chinese, else English.
func (WindowsPlatform) DefaultLang() string {
	id, _, _ := procGetUserUILanguage.Call()
	if id&0x3ff == 0x04 { // LANG_CHINESE
		return "zh"
	}
	return "en"
}

// HostName is the name of this computer.
func (WindowsPlatform) HostName() string {
	h, _ := os.Hostname()
	return h
}

// DetachConsole lets the console window go when it was made for this program alone (a double click in the Explorer):
// the client shows a window of its own. A console that a person typed the command into stays.
func DetachConsole() {
	var pids [4]uint32
	n, _, _ := procGetConsoleProcs.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
	if n == 1 {
		procFreeConsole.Call()
	}
}
