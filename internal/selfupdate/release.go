// Package selfupdate lets "maillens serve" replace itself with another build that is published in a release folder,
// with no more than a moment of a millisecond or so in which the port is closed (docs/auto_update.md).
//
// The process that is started by hand or by a task stays as a launcher (Launcher) and runs the service as a child. The
// service looks for a release (Watcher), puts the new program in the place of its own file and tells the launcher
// (Link). The launcher starts the new program, which takes the port over from the running service, and goes back to the
// previous program when the new one does not work. The design and most of the code come from two other programs of the
// same author, where they have run for a while: the launcher and the takeover of the port from one, the check of a
// manifest, the copy of a program with its size and sha256 and the exchange of the files from the other.
package selfupdate

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// Name is the first word that "maillens -version" prints.
	Name = "maillens"
	// ManifestName is the manifest in the release folder. It has the name of the configuration file, in another folder.
	ManifestName = "maillens.json"
)

// ErrSignature means that a manifest was not signed with the key of this computer.
var ErrSignature = errors.New("the manifest is not signed with the update.hmac_key of this computer")

// Release reads the release published in a folder, straight from the disk or the share: the service does not ask a web
// server, so a program whose pages are broken still finds the release that repairs it. It is a Source that accepts only
// a manifest signed with the key, whose program lies next to it.
type Release struct {
	folder string
	key    string
}

// NewRelease is the release in folder, signed with key.
func NewRelease(folder, key string) *Release {
	return &Release{folder: folder, key: key}
}

// Address is the manifest file.
func (r *Release) Address() string { return filepath.Join(r.folder, ManifestName) }

// Sign is the signature of a release: the HMAC-SHA256 of "version|sha256|size" with update.hmac_key, as
// scripts\release.ps1 computes it.
func Sign(key, version, sha256Hex string, size int64) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = fmt.Fprintf(mac, "%s|%s|%d", version, sha256Hex, size)
	return hex.EncodeToString(mac.Sum(nil))
}

// Manifest reads the manifest and checks it and its signature.
func (r *Release) Manifest(context.Context) (Manifest, error) {
	data, err := readLimited(r.Address(), MaxManifestBytes)
	if err != nil {
		return Manifest{}, fmt.Errorf("read the manifest: %w", err)
	}
	m, err := ParseManifest(data)
	if err != nil {
		return Manifest{}, err
	}
	var signed struct {
		HMAC string `json:"hmac"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &signed); err != nil {
		return Manifest{}, ErrSignature
	}
	want := Sign(r.key, m.LatestVersion, m.SHA256, m.Size)
	if r.key == "" || !hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(signed.HMAC))), []byte(want)) {
		return Manifest{}, ErrSignature
	}
	// The signature does not cover the address, and a path could lead to another computer.
	if name := m.PackageURL; name == "." || name == ".." || strings.ContainsAny(name, `/\:`) {
		return Manifest{}, fmt.Errorf("%w: package_url has to be the name of a file next to the manifest", ErrManifest)
	}
	return m, nil
}

// Open opens the program of the release.
func (r *Release) Open(_ context.Context, m Manifest) (io.ReadCloser, int64, error) {
	f, err := os.Open(filepath.Join(r.folder, m.PackageURL))
	if err != nil {
		return nil, 0, fmt.Errorf("open the program: %w", err)
	}
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		_ = f.Close()
		return nil, 0, errors.New("package_url is not a file")
	}
	return f, st.Size(), nil
}

func readLimited(path string, limit int) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err == nil && len(data) > limit {
		err = fmt.Errorf("%s is longer than %d bytes", filepath.Base(path), limit)
	}
	return data, err
}
