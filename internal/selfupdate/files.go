package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ErrMismatch means the program that was read is not the one the manifest describes: it has another size or hash.
// That is also what a release looks like while it is still being copied, so it is not final: it is tried again later.
var ErrMismatch = errors.New("the program is not the one the manifest describes")

// StagedPath is where a downloaded program waits. It is next to the running program, so that putting it in place is a
// rename within one folder.
func StagedPath(exe string) string { return withSuffix(exe, ".new") }

// PreviousPath is where the program of a version is kept when a newer one takes its place.
func PreviousPath(exe, version string) string { return withSuffix(exe, ".old-"+safeName(version)) }

// NextPath is where the copy of the staged program waits for the moment it takes the place of the running one. It is
// not a ".exe", so a folder window (Explorer, also one that shows the folder over a share) does not open it to read its
// icon, and it is there for a moment only.
func NextPath(exe string) string { return strings.TrimSuffix(exe, filepath.Ext(exe)) + ".next" }

func withSuffix(exe, suffix string) string {
	ext := filepath.Ext(exe)
	return strings.TrimSuffix(exe, ext) + suffix + ext
}

// safeName keeps what may be part of a file name on every system; a version is one of those already.
func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '.', r == '_', r == '-', r == '+':
			return r
		}
		return '_'
	}, NormalizeVersion(s))
}

// downloadIdle is how long a download may go without receiving a byte before it is given up, so that a server or a
// proxy that stops answering cannot hold the updater for good.
var downloadIdle = 2 * time.Minute

// idleTimer pushes the deadline of a download back with every read that returns data.
type idleTimer struct {
	r io.Reader
	t *time.Timer
}

func (i idleTimer) Read(p []byte) (int, error) {
	n, err := i.r.Read(p)
	if n > 0 {
		i.t.Reset(downloadIdle)
	}
	return n, err
}

// Download reads the program of a manifest into dest. The file is only there when its size and its sha256 are the
// ones of the manifest: it is written to a file of its own name plus ".part" and renamed when it is right. A source
// that sends nothing for downloadIdle is given up on (for an http(s) source; a file that is read from a share that
// stops answering is left to the system).
func Download(ctx context.Context, src Source, m Manifest, dest string) error {
	reading, stop := context.WithCancel(ctx)
	defer stop()
	idle := time.AfterFunc(downloadIdle, stop)
	defer idle.Stop()
	rc, size, err := src.Open(reading, m)
	if err != nil {
		return err
	}
	defer rc.Close()
	if size >= 0 && size != m.Size {
		return fmt.Errorf("%w: it is %d bytes, the manifest says %d", ErrMismatch, size, m.Size)
	}
	part := dest + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return fmt.Errorf("write the program: %w", err)
	}
	sum := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, sum), io.LimitReader(idleTimer{rc, idle}, m.Size+1))
	closeErr := f.Close()
	fail := func(err error) error {
		_ = os.Remove(part)
		return err
	}
	switch {
	case copyErr != nil:
		if ctx.Err() == nil && reading.Err() != nil {
			copyErr = fmt.Errorf("nothing was received for %s", downloadIdle)
		}
		return fail(fmt.Errorf("read the program: %w", copyErr))
	case closeErr != nil:
		return fail(fmt.Errorf("write the program: %w", closeErr))
	case n != m.Size:
		return fail(fmt.Errorf("%w: it is %d bytes or more, the manifest says %d", ErrMismatch, n, m.Size))
	case hex.EncodeToString(sum.Sum(nil)) != m.SHA256:
		return fail(fmt.Errorf("%w: its sha256 is not the one of the manifest", ErrMismatch))
	}
	// a virus scanner looks at a new program when it is closed
	if err := renameWait(part, dest, freeWait); err != nil {
		return fail(fmt.Errorf("write the program: %w", err))
	}
	return nil
}

// renameRetry renames a small file of the updater's own. A virus scanner or the search indexer may hold a new file for
// a moment, which Windows reports as an error, so a failure is tried again for a second.
func renameRetry(from, to string) error { return renameWait(from, to, time.Second) }

var (
	// freeWait is how long a new file that something else holds is waited for while the service works as usual: a
	// virus scanner may look at a new program for some seconds before it lets it be renamed.
	freeWait = 30 * time.Second
	// swapWait is how long Swap waits for a file that something else holds. It is short: the files it renames were
	// free a moment before.
	swapWait = 5 * time.Second
)

// renameWait renames a file, trying again for up to wait while Windows refuses it. A file that is missing is not waited
// for.
func renameWait(from, to string, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		err := os.Rename(from, to)
		if err == nil || errors.Is(err, os.ErrNotExist) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// PrepareNext makes the file that takes the place of the running program: a copy of the staged program at NextPath,
// checked against sum, the sha256 of the manifest. It runs once the release has been examined, while the service works
// as usual.
//
// It is a copy and not the staged file itself because whatever looked at the staged program after its download (a
// virus scanner, a folder window that reads the icon of a new program, also over a share) may hold it, and Windows
// refuses to rename a file that is held that way for as long as it is held, while it still lets it be read. The copy is
// written to a file of its own name plus ".part" and renamed, which also shows that nothing holds it: a virus scanner
// looks at a new file when it is closed, and is waited for.
func PrepareNext(exe, staged, sum string) (string, error) {
	next := NextPath(exe)
	part := next + ".part"
	_ = os.Remove(next)
	_ = os.Remove(part)
	if err := copyChecked(staged, part, sum); err != nil {
		_ = os.Remove(part)
		return "", fmt.Errorf("copy the new program: %w", err)
	}
	if err := renameWait(part, next, freeWait); err != nil {
		_ = os.Remove(part)
		return "", fmt.Errorf("get the copy of the new program ready: %w", err)
	}
	return next, nil
}

// Swap puts the program at next (see PrepareNext) where the running one is. The running program is renamed (Windows
// lets a running program be renamed but neither overwritten nor deleted), kept under PreviousPath for a manual way back,
// and next takes its name. When that fails the running program gets its name back, so nothing changes.
func Swap(exe, next, currentVersion string) (previous string, err error) {
	previous = PreviousPath(exe, currentVersion)
	if err := os.Remove(previous); err != nil && !errors.Is(err, os.ErrNotExist) {
		// An older copy of this very version is still in use (the launcher that was started from it runs on): it
		// stays, and this one gets a name of its own.
		previous = PreviousPath(exe, currentVersion+"-"+time.Now().UTC().Format("20060102T150405"))
	}
	if err := renameWait(exe, previous, swapWait); err != nil {
		return "", fmt.Errorf("move the running program aside: %w", err)
	}
	if err := renameWait(next, exe, swapWait); err != nil {
		if back := renameWait(previous, exe, swapWait); back != nil {
			return "", fmt.Errorf("put the new program in place: %v; and the running program could not be put back: %w", err, back)
		}
		return "", fmt.Errorf("put the new program in place: %w", err)
	}
	pruneOld(exe, 3)
	return previous, nil
}

// copyChecked copies a file and makes sure that what was copied has the sha256 want. The source is only read, which
// Windows allows while a virus scanner or a folder window holds it.
func copyChecked(from, to, want string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(out, h), in)
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return copyErr
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return fmt.Errorf("%w: the staged program has changed since it was downloaded", ErrMismatch)
	}
	return nil
}

// pruneOld deletes the oldest kept programs, keeping the newest keep of them. A program that is still running (the
// launcher, which stays the program it was started as) cannot be deleted and stays.
func pruneOld(exe string, keep int) {
	dir, base := filepath.Split(exe)
	ext := filepath.Ext(base)
	prefix := strings.TrimSuffix(base, ext) + ".old-"
	entries, err := os.ReadDir(dirOrDot(dir))
	if err != nil {
		return
	}
	type kept struct {
		name string
		at   time.Time
	}
	var found []kept
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) || !strings.HasSuffix(e.Name(), ext) {
			continue
		}
		if info, err := e.Info(); err == nil {
			found = append(found, kept{e.Name(), info.ModTime()})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].at.After(found[j].at) })
	for i := keep; i < len(found); i++ {
		_ = os.Remove(filepath.Join(dirOrDot(dir), found[i].name))
	}
}

func dirOrDot(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

// Marker is left next to the program by the service that puts a new one in place, so that the new one can say that it
// has taken over.
type Marker struct {
	From          string    `json:"from"`
	To            string    `json:"to"`
	SHA256        string    `json:"sha256"`
	At            time.Time `json:"at"`
	WaitedSeconds int64     `json:"waited_seconds"`
}

// MarkerPath is where the marker of the program at exe is.
func MarkerPath(exe string) string { return exe + ".update.json" }

// WriteMarker stores a marker, through a temporary file so that a half-written one is never read.
func WriteMarker(exe string, m Marker) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp := MarkerPath(exe) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return renameRetry(tmp, MarkerPath(exe))
}

// TakeMarker reads the marker of the program at exe and removes it. ok is false when there is none (or it cannot be
// read: it only says that an update took place, nothing depends on it).
func TakeMarker(exe string) (m Marker, ok bool) {
	path := MarkerPath(exe)
	data, err := os.ReadFile(path)
	if err != nil {
		return Marker{}, false
	}
	_ = os.Remove(path)
	if json.Unmarshal(data, &m) != nil || m.To == "" {
		return Marker{}, false
	}
	return m, true
}
