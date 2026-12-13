package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestTheAutomaticUpdateIsOffByDefaultAndCheckedWhenItIsOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config", "maillens.json")
	cfg, err := parse([]byte(`{"postgres": {"password": "pw"}}`), path)
	if err != nil || cfg.Update.Enabled || cfg.Update.IntervalMinutes != 5 {
		t.Fatalf("defaults: %+v %v", cfg.Update, err)
	}
	cfg, err = parse([]byte(`{"update": {"enabled": true, "release_dir": "releases", "hmac_key": " k ", "interval_minutes": 1}}`), path)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(filepath.Dir(filepath.Dir(path)), "releases"); cfg.Update.ReleaseDir != want || cfg.Update.HMACKey != "k" {
		t.Errorf("a relative folder is relative to the folder above config, the key is trimmed: %+v", cfg.Update)
	}
	abs := filepath.Join(t.TempDir(), "cd")
	cfg, err = parse([]byte(`{"update": {"enabled": true, "release_dir": `+quote(abs)+`, "hmac_key": "k"}}`), path)
	if err != nil || cfg.Update.ReleaseDir != abs {
		t.Errorf("an absolute folder stays: %+v %v", cfg.Update, err)
	}
	for name, c := range map[string]struct{ json, want string }{
		"no folder":            {`{"update": {"enabled": true, "hmac_key": "k"}}`, "update.release_dir"},
		"no key":               {`{"update": {"enabled": true, "release_dir": "cd", "hmac_key": "  "}}`, "update.hmac_key"},
		"no time between":      {`{"update": {"interval_minutes": 0}}`, "update.interval_minutes"},
		"more than a day":      {`{"update": {"interval_minutes": 1441}}`, "update.interval_minutes"},
		"a key that is a list": {`{"update": {"hmac_key": ["k"]}}`, "hmac_key"},
	} {
		if _, err := parse([]byte(c.json), path); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: want an error about %q, got %v", name, c.want, err)
		}
	}
	// off, the folder and the key are not needed
	if _, err := parse([]byte(`{"update": {"enabled": false}}`), path); err != nil {
		t.Error(err)
	}
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }
