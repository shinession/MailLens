package client

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"maillens/internal/logx"
)

// RunOptions are the flags of "maillens client".
type RunOptions struct {
	Version string
	Hidden  bool // start in the notification area, without the window (the start with Windows)
	Restart bool // started by the program itself after an update: wait for the old one to end
	// UIOnly shows no window: the address of the page of the client goes to stdout, and Ctrl+C ends it (tests, and a
	// computer without WebView2 can open the address in a browser).
	UIOnly bool
	Stdout io.Writer
}

// Run is the client: it returns the exit code of the program.
func Run(ro RunOptions) int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "maillens client:", err)
		return 1
	}
	dirs, err := DefaultDirs()
	if err != nil {
		fmt.Fprintln(os.Stderr, "maillens client:", err)
		return 1
	}
	if d := os.Getenv("MAILLENS_CLIENT_DIR"); d != "" { // tests: a profile of their own
		dirs = Dirs{Roaming: filepath.Join(d, "roaming"), Local: filepath.Join(d, "local")}
	}
	if !ro.UIOnly {
		DetachConsole()
	}
	log, closer, err := logx.New(filepath.Join(dirs.Local, "logs"), "info")
	if err != nil {
		fmt.Fprintln(os.Stderr, "maillens client: log folder:", err)
		return 1
	}
	defer closer.Close()
	release, first := singleInstance(dirs, ro.Restart)
	if !first {
		log.Info("the client runs already: its window is shown")
		return 0
	}
	defer release()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	win := &winUI{log: log, ready: make(chan struct{})}
	plat := WindowsPlatform{Owner: win.owner}
	app, err := NewApp(ctx, Options{
		Version: ro.Version, Exe: exe, Dirs: dirs, Preset: Preset(filepath.Dir(exe)), Open: DefaultOpen, Watch: DefaultWatch, Down: OutlookDown,
		Platform: plat, Log: log,
	})
	if err != nil {
		log.Error("the client cannot start", "error", err)
		fmt.Fprintln(os.Stderr, "maillens client:", err)
		return 1
	}
	ui, err := NewUI(app)
	if err != nil {
		log.Error("the page of the client cannot be opened", "error", err)
		return 1
	}
	defer ui.Close()
	log.Info("the client starts", "version", ro.Version, "hidden", ro.Hidden, "window", !ro.UIOnly)

	restart, hidden := false, ro.Hidden
	if ro.UIOnly {
		con := &consoleUI{stop: stop}
		app.SetUI(con)
		app.Start()
		fmt.Fprintln(ro.Stdout, ui.StartURL())
		<-ctx.Done()
		restart = con.restart
	} else {
		win.app, win.ui, win.dataDir = app, ui, dirs.Local
		app.SetUI(win)
		app.Start()
		win.run(ro.Hidden)
		restart, hidden = win.wantsRestart()
	}
	app.Stop()
	log.Info("the client ends", "restart", restart)
	if restart {
		args := []string{"client", "-restart"}
		if hidden && !ro.UIOnly {
			args = append(args, "-hidden")
		}
		if ro.UIOnly {
			args = append(args, "-ui-only")
		}
		cmd := exec.Command(exe, args...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000} // CREATE_NO_WINDOW: the client shows its own window
		if err := cmd.Start(); err != nil {
			log.Error("the updated program cannot be started: start MailLens again", "error", err)
			return 1
		}
	}
	return 0
}

// consoleUI is the "window" of a client that shows none (UIOnly): quitting ends it.
type consoleUI struct {
	stop    context.CancelFunc
	restart bool
}

func (c *consoleUI) Show()    {}
func (c *consoleUI) Hide()    {}
func (c *consoleUI) Quit()    { c.stop() }
func (c *consoleUI) Restart() { c.restart = true; c.stop() }
