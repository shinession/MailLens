//go:build e2efake

package client

import (
	"log/slog"
	"os"

	"maillens/internal/source"
	"maillens/internal/source/fake"
)

// A build with the tag e2efake (tests only, never a release) reads the mailbox from the JSON file named by
// MAILLENS_FAKE_OUTLOOK instead of Outlook (internal/source/fake), and the start with Windows uses the entry named by
// MAILLENS_E2E_AUTOSTART_NAME instead of the one of the client.
func init() {
	if p := os.Getenv("MAILLENS_FAKE_OUTLOOK"); p != "" {
		DefaultOpen = func([]string, *slog.Logger) (source.Source, error) { return fake.Load(p) }
		DefaultWatch = func(*slog.Logger) (source.Watcher, error) { return fake.Load(p) }
	}
	if n := os.Getenv("MAILLENS_E2E_AUTOSTART_NAME"); n != "" {
		autostartName = n
	}
}
