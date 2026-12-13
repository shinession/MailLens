package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// Update is the automatic update of "maillens serve" (docs/auto_update.md): the process that was started stays as a
// launcher, the service runs as its child, looks for a release now and then, and a new program takes the port over
// from the running one. A release is a folder with the program and its manifest (maillens.json, not to be mistaken for
// the configuration file of the same name), signed with HMACKey.
type Update struct {
	Enabled bool `json:"enabled"`
	// ReleaseDir is the folder of the releases: the manifest maillens.json and the program it names. A relative folder
	// is relative to the folder above config, like the other folders of the settings.
	ReleaseDir string `json:"release_dir"`
	// HMACKey checks the signature of a manifest; scripts\release.ps1 signs with the same key. It is a secret like the
	// others of this file.
	HMACKey string `json:"hmac_key"`
	// IntervalMinutes is the time between two looks for a release.
	IntervalMinutes int `json:"interval_minutes"`
}

func (c *Config) normalizeUpdate() {
	u := &c.Update
	u.HMACKey = strings.TrimSpace(u.HMACKey)
	if d := strings.TrimSpace(u.ReleaseDir); d != "" && !filepath.IsAbs(d) {
		u.ReleaseDir = filepath.Join(c.BaseDir, d)
	} else {
		u.ReleaseDir = d
	}
}

func (c *Config) validateUpdate() error {
	u := c.Update
	if u.IntervalMinutes < 1 || u.IntervalMinutes > 1440 {
		return fmt.Errorf("update.interval_minutes %d must be between 1 and 1440", u.IntervalMinutes)
	}
	if !u.Enabled {
		return nil
	}
	switch {
	case u.ReleaseDir == "":
		return errors.New("update.release_dir is empty: the automatic update needs the folder of the releases")
	case u.HMACKey == "":
		return errors.New("update.hmac_key is empty: the automatic update needs the key that the releases are signed with")
	}
	return nil
}
