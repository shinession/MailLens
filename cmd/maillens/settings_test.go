package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"maillens/internal/config"
)

func TestUnknownSettingsAreNamedNotFailed(t *testing.T) {
	none := &config.Config{Path: `C:\maillens\config\maillens.json`}
	if line := unknownLine(none); line != "" {
		t.Errorf("check without unknown keys: %q", line)
	}
	var quiet bytes.Buffer
	warnUnknown(slog.New(slog.NewTextHandler(&quiet, nil)), none)
	if quiet.Len() != 0 {
		t.Errorf("a warning without unknown keys: %q", quiet.String())
	}

	some := &config.Config{Path: `C:\maillens\config\maillens.json`, Unknown: []string{"postgres.databse", "smtp.hots"}}
	line := unknownLine(some)
	for _, part := range []string{"not known to this version", "ignored", "misspelt", "newer version", "postgres.databse, smtp.hots"} {
		if !strings.Contains(line, part) {
			t.Errorf("check line %q lacks %q", line, part)
		}
	}
	var out bytes.Buffer
	warnUnknown(slog.New(slog.NewTextHandler(&out, nil)), some)
	logged := out.String()
	for _, part := range []string{"level=WARN", "not known to this version", `keys="postgres.databse, smtp.hots"`, "maillens.json"} {
		if !strings.Contains(logged, part) {
			t.Errorf("warning %q lacks %q", logged, part)
		}
	}
}

// The rows of check about the configuration: the file, and a WARN row with the keys it does not know, if any; FAILED
// for a file that does not load.
func TestCheckShowsUnknownKeysAsAWarning(t *testing.T) {
	var rows []string
	row := func(label, status, detail string) { rows = append(rows, label+"|"+status+"|"+detail) }
	path := writeConfig(t, `{"postgres": {"password": "pw"}}`)
	if cfg, ok := checkConfig(path, row); !ok || cfg == nil || strings.Join(rows, "\n") != "configuration|ok|"+cfg.Path {
		t.Errorf("without unknown keys: %v %q", ok, rows)
	}
	rows = nil
	path = writeConfig(t, `{"postgres": {"password": "pw"}, "smtp": {"hots": "x"}}`)
	if _, ok := checkConfig(path, row); !ok || len(rows) != 2 || !strings.HasPrefix(rows[0], "configuration|ok|") ||
		!strings.HasPrefix(rows[1], "configuration|WARN|"+unknownWhy) || !strings.HasSuffix(rows[1], ": smtp.hots") {
		t.Errorf("with an unknown key: %v %q", ok, rows)
	}
	rows = nil
	path = writeConfig(t, `{"postgres": {"port": "5432"}}`)
	if cfg, ok := checkConfig(path, row); ok || cfg != nil || len(rows) != 1 || !strings.HasPrefix(rows[0], "configuration|FAILED|") {
		t.Errorf("a wrong value: %v %q", ok, rows)
	}
}

// Every command that opens its log names the keys it does not know there and goes on: each gets as far as the
// database, which does not answer (nothing listens on port 1), so nothing else is touched.
func TestCommandsWithUnknownKeysWarnAndGoOn(t *testing.T) {
	for _, args := range [][]string{{"gc", "-dry-run"}, {"dedupe"}, {"fixsenders", "-as", "owner@example.com"}, {"hook", "-dry-run"},
		{"sync"}, {"serve"}, {"run"}} {
		t.Run(args[0], func(t *testing.T) {
			path := writeConfig(t, `{"postgres": {"host": "127.0.0.1", "port": 1, "password": "pw", "databse": "x"},
				"a_key_of_a_newer_version": 1,
				"smtp": {"host": "h", "from": "maillens@example.com"}, "hooks": {"unread_notify": {"enabled": false, "to": "jane.doe@example.com"}}}`)
			var out, errOut bytes.Buffer
			if code := run(append(args, "-config", path), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "PostgreSQL") {
				t.Fatalf("it must get as far as the database: %d %q %q", code, out.String(), errOut.String())
			}
			logs := filepath.Join(filepath.Dir(filepath.Dir(path)), "logs")
			entries, err := os.ReadDir(logs)
			if err != nil {
				t.Fatal(err)
			}
			var all string
			for _, e := range entries {
				b, err := os.ReadFile(filepath.Join(logs, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				all += string(b)
			}
			if strings.Count(all, "not known to this version") != 1 || !strings.Contains(all, `keys="a_key_of_a_newer_version, postgres.databse"`) {
				t.Errorf("one warning with the keys expected in the log:\n%s", all)
			}
		})
	}
}
