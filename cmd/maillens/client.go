package main

import (
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"

	"maillens/internal/client"
	"maillens/internal/config"
	"maillens/internal/version"
)

// cmdClient is the client of maillens (docs/client.md): a window that signs in to a page of the database and keeps the
// mailbox of this computer's Outlook in sync through it. A double click on maillens.exe without a config file starts it.
func cmdClient(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("client", flag.ContinueOnError)
	flags.SetOutput(stderr)
	hidden := flags.Bool("hidden", false, "start in the notification area, without the window (the start with Windows)")
	restart := flags.Bool("restart", false, "started by the client itself after an update: wait for the old one to end")
	uiOnly := flags.Bool("ui-only", false, "show no window: print the address of the page of the client, for a browser (Ctrl+C ends it)")
	if code, ok := parseFlags(flags, args); !ok {
		return code
	}
	return client.Run(client.RunOptions{Version: version.Version, Hidden: *hidden, Restart: *restart, UIOnly: *uiOnly, Stdout: stdout})
}

// clientMode says whether maillens.exe started without arguments is the client: there is no config file next to it.
func clientMode() bool {
	_, err := os.Stat(config.DefaultPath())
	return errors.Is(err, fs.ErrNotExist)
}
