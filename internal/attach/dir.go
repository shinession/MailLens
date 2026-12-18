// Package attach keeps the files of the attachments. A file is named after the MD5 of its content and its type,
// <md5>.<type>, and lives in a sub folder named after the first two characters of the MD5, so that a folder never holds
// tens of thousands of files. However many mails carry the same file, one copy is kept.
//
// MD5 is the name of a file here, not a security measure: it is how the same content is recognised.
package attach

import (
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// tmpName is the staging folder inside the attachment folder. A file is saved there first and moved to its place once
// its MD5 is known, on the same volume, so that a move is atomic and an interrupted run leaves no half file in place.
const tmpName = ".tmp"

var uidRe = regexp.MustCompile(`^[0-9a-f]{32}\.[a-z0-9]{1,10}$`)

// ValidUID reports whether uid has the form <md5>.<type>. A uid is used to build a path, so nothing else may pass.
func ValidUID(uid string) bool { return uidRe.MatchString(uid) }

// Dir is the attachment folder.
type Dir struct {
	root string
}

// Open uses the folder as the attachment folder and creates it (and its staging folder) when needed.
func Open(root string) (*Dir, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("the attachment folder is not set (attachments.dir)")
	}
	if err := os.MkdirAll(filepath.Join(root, tmpName), 0o700); err != nil {
		return nil, fmt.Errorf("attachment folder: %w", err)
	}
	return &Dir{root: root}, nil
}

// OpenExisting uses a folder that must exist already as an attachment folder to read from: the attachment folder of
// another mailbox, which a page of a register hands files out of. Nothing is created.
func OpenExisting(root string) (*Dir, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("no attachment folder")
	}
	fi, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("attachment folder: %w", err)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("attachment folder %s is not a folder", root)
	}
	return &Dir{root: root}, nil
}

// Root is the folder itself.
func (d *Dir) Root() string { return d.root }

// TempPath returns a new path in the staging folder, for a file that is about to be saved there.
func (d *Dir) TempPath() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return filepath.Join(d.root, tmpName, hex.EncodeToString(b[:])+".part"), nil
}

// Discard removes a staged file that is not wanted after all.
func (d *Dir) Discard(tmp string) { _ = os.Remove(tmp) }

// Stored is where a committed file ended up.
type Stored struct {
	UID  string // <md5>.<type>
	MD5  string
	Type string
	Size int64
	New  bool // false when the same file was in the folder already
}

// Path returns the path of the file with this uid. It refuses anything that is not a uid.
func (d *Dir) Path(uid string) (string, error) {
	if !ValidUID(uid) {
		return "", fmt.Errorf("%q is not an attachment uid", uid)
	}
	return filepath.Join(d.root, uid[:2], uid), nil
}

// Commit takes a staged file: it computes the MD5, and moves the file to <md5>.<type> unless the folder holds that file
// already, in which case the staged file is removed. A file of the same name but another size is a damaged copy and is
// replaced. fileType is normalised (see NormalizeType).
func (d *Dir) Commit(tmp, fileType string) (Stored, error) {
	f, err := os.Open(tmp)
	if err != nil {
		return Stored{}, fmt.Errorf("open the saved attachment: %w", err)
	}
	h := md5.New()
	size, err := io.Copy(h, f)
	_ = f.Close()
	if err != nil {
		return Stored{}, fmt.Errorf("read the saved attachment: %w", err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	typ := NormalizeType(fileType)
	st := Stored{UID: sum + "." + typ, MD5: sum, Type: typ, Size: size}

	dest, err := d.Path(st.UID)
	if err != nil {
		return Stored{}, err
	}
	if fi, err := os.Stat(dest); err == nil && fi.Size() == size {
		_ = os.Remove(tmp)
		return st, nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return Stored{}, fmt.Errorf("attachment folder: %w", err)
	}
	if err := os.Rename(tmp, dest); err != nil {
		return Stored{}, fmt.Errorf("move the attachment into place: %w", err)
	}
	st.New = true
	return st, nil
}

// File opens the stored file with this uid for reading.
func (d *Dir) File(uid string) (*os.File, error) {
	p, err := d.Path(uid)
	if err != nil {
		return nil, err
	}
	return os.Open(p)
}

// Remove deletes the stored file with this uid. A file that is not there is not an error.
func (d *Dir) Remove(uid string) error {
	p, err := d.Path(uid)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// Size returns the size of the stored file, and whether it exists.
func (d *Dir) Size(uid string) (int64, bool) {
	p, err := d.Path(uid)
	if err != nil {
		return 0, false
	}
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return 0, false
	}
	return fi.Size(), true
}

// SweepTemp removes staged files older than maxAge: what a run that was killed left behind.
func (d *Dir) SweepTemp(maxAge time.Duration) (removed int, err error) {
	dir := filepath.Join(d.root, tmpName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if os.Remove(filepath.Join(dir, e.Name())) == nil {
			removed++
		}
	}
	return removed, nil
}

// FreeBytes is the free space of the volume that holds the folder, as far as the current user may use it.
func (d *Dir) FreeBytes() (int64, error) { return freeBytes(d.root) }

var typeRe = regexp.MustCompile(`^[a-z0-9]{1,10}$`)

// NormalizeType makes a file type usable in a file name: lower case, without the dot, letters and digits only, at most
// ten of them. Anything else (no type, a type with spaces) becomes "bin".
func NormalizeType(t string) string {
	t = strings.ToLower(strings.TrimLeft(strings.TrimSpace(t), "."))
	if typeRe.MatchString(t) {
		return t
	}
	return "bin"
}

// TypeOf returns the file type of an attachment from its name: the extension after the last dot, normalised.
func TypeOf(fileName string) string {
	name := strings.TrimSpace(fileName)
	if i := strings.LastIndexAny(name, `\/`); i >= 0 {
		name = name[i+1:]
	}
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return "bin"
	}
	return NormalizeType(name[i+1:])
}
