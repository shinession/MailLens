package client

import (
	"context"
	"crypto/md5" // #nosec G501 -- the MD5 names a file (internal/attach), it is no security measure
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"maillens/internal/attach"
	"maillens/internal/engine"
	"maillens/internal/ingest"
)

// Files is the attachment folder of the page, for the engine (engine.AttachmentFiles): Outlook saves a file into a
// staging folder of this computer, and Commit names it by its MD5 and uploads it unless the page holds it already. The
// page computes the MD5 again and keeps the file only when it is the one its name says.
type Files struct {
	r       *Remote
	staging string
	ctx     context.Context

	mu     sync.Mutex
	free   int64
	freeAt time.Time
}

var _ engine.AttachmentFiles = (*Files)(nil)

// NewFiles uses the staging folder (made when needed; what a run that was killed left there is removed) and uploads to
// the page of r. ctx ends the uploads of a run that stops.
func NewFiles(ctx context.Context, r *Remote, staging string) (*Files, error) {
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return nil, fmt.Errorf("the staging folder of the attachments: %w", err)
	}
	if entries, err := os.ReadDir(staging); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && !e.IsDir() && time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(filepath.Join(staging, e.Name()))
			}
		}
	}
	return &Files{r: r, staging: staging, ctx: ctx}, nil
}

// TempPath returns a new path in the staging folder.
func (f *Files) TempPath() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return filepath.Join(f.staging, hex.EncodeToString(b[:])+".part"), nil
}

// Discard removes a staged file.
func (f *Files) Discard(tmp string) { _ = os.Remove(tmp) }

// Commit names the staged file by its MD5 and its type and uploads it unless the page holds the same file already. The
// staged file is gone afterwards, whatever happened.
func (f *Files) Commit(tmp, fileType string) (attach.Stored, error) {
	defer f.Discard(tmp)
	file, err := os.Open(tmp)
	if err != nil {
		return attach.Stored{}, fmt.Errorf("open the saved attachment: %w", err)
	}
	defer file.Close()
	h := md5.New() // #nosec G401 -- see the import
	size, err := io.Copy(h, file)
	if err != nil {
		return attach.Stored{}, fmt.Errorf("read the saved attachment: %w", err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	typ := attach.NormalizeType(fileType)
	st := attach.Stored{UID: sum + "." + typ, MD5: sum, Type: typ, Size: size}
	if have, err := f.has(st.UID); err != nil {
		return attach.Stored{}, err
	} else if have == size {
		return st, nil
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return attach.Stored{}, err
	}
	var out struct {
		New bool `json:"new"`
	}
	if err := f.put(st.UID, file, size, &out); err != nil {
		return attach.Stored{}, err
	}
	st.New = out.New
	return st, nil
}

// has is the size of the file on the page, or -1 when the page does not hold it.
func (f *Files) has(uid string) (int64, error) {
	req, err := http.NewRequestWithContext(f.ctx, http.MethodHead, f.r.base+strings.TrimSuffix(ingest.Path, "/")+"/files/"+uid, nil)
	if err != nil {
		return 0, err
	}
	f.r.headers(req)
	resp, err := f.r.hc.Do(req)
	if err != nil {
		return 0, fmt.Errorf("the page cannot be reached: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return resp.ContentLength, nil
	case http.StatusNotFound:
		return -1, nil
	}
	return 0, answer(resp, nil)
}

func (f *Files) put(uid string, body io.Reader, size int64, out any) error {
	req, err := http.NewRequestWithContext(f.ctx, http.MethodPut, f.r.base+strings.TrimSuffix(ingest.Path, "/")+"/files/"+uid, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	f.r.headers(req)
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := f.r.hc.Do(req)
	if err != nil {
		return fmt.Errorf("upload the attachment: %w", err)
	}
	defer resp.Body.Close()
	return answer(resp, out)
}

// FreeBytes is the free space of the attachment folder of the page, asked again at most every minute.
func (f *Files) FreeBytes() (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.freeAt.IsZero() && time.Since(f.freeAt) < time.Minute {
		return f.free, nil
	}
	var sp ingest.Space
	if err := f.r.do(f.ctx, http.MethodGet, strings.TrimSuffix(ingest.Path, "/")+"/space", nil, &sp, nil); err != nil {
		return 0, err
	}
	if sp.Free < 0 {
		return 0, fmt.Errorf("the page does not know its free space")
	}
	f.free, f.freeAt = sp.Free, time.Now()
	return f.free, nil
}
