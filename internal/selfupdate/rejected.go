package selfupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"
)

// keepRejected is how many rejected releases are remembered.
const keepRejected = 20

// Rejected is the file that lists the releases that were taken back on this computer, so that they are not installed
// again. A release is known by the sha256 of its program: another build is tried, whatever its version.
type Rejected string

// RejectedFile is the list of the program at exe, next to it.
func RejectedFile(exe string) Rejected { return Rejected(exe + ".rejected.json") }

// Rejection is a release that was taken back.
type Rejection struct {
	SHA256  string    `json:"sha256"`
	Version string    `json:"version"`
	Reason  string    `json:"reason"`
	At      time.Time `json:"at"`
}

func (r Rejected) list() ([]Rejection, error) {
	data, err := os.ReadFile(string(r))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Rejection
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("%s is not a list of releases: %w", string(r), err)
	}
	return list, nil
}

// Reason says why the release with this sha256 must not be installed, and whether that is so. A list that cannot be
// read keeps every release out: it may name this one.
func (r Rejected) Reason(sha string) (string, bool) {
	list, err := r.list()
	if err != nil {
		return "the list of releases taken back cannot be read: " + err.Error(), true
	}
	for i := len(list) - 1; i >= 0; i-- {
		if strings.EqualFold(list[i].SHA256, sha) {
			return list[i].Reason, true
		}
	}
	return "", false
}

// Add records a release that was taken back.
func (r Rejected) Add(x Rejection) error {
	list, err := r.list()
	if err != nil {
		list = nil // a list that cannot be read is replaced
	}
	list = append(list, x)
	if len(list) > keepRejected {
		list = list[len(list)-keepRejected:]
	}
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	tmp := string(r) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return rename(tmp, string(r))
}

// rename renames a file. A virus scanner or the search indexer may hold a new file for a moment, which Windows reports
// as an error, so a failure is tried again a few times.
func rename(from, to string) error {
	var err error
	for i := 0; i < 5; i++ {
		if err = os.Rename(from, to); err == nil || errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}
