package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"maillens/internal/access"
	"maillens/internal/model"
)

// Attachments that Office opens. The Dash application opens a file of an Excel, Word or PowerPoint type by handing Office an
// address through the scheme of the program (ms-excel:ofe|u|http://host/file.xlsx), and Office fetches the file itself. That
// works here too, with one difference: Office has no cookie of the browser, so the address cannot be the download of the
// page, which needs a session. The page asks for a link instead (officeLink): an address that holds a token, is good for ten
// minutes, and opens exactly one attachment for exactly the person who asked. The files of the link are served by officeFile.

// OfficeOptions say which attachments open in Office. The zero value opens none.
type OfficeOptions struct {
	Enabled bool
	// Mode is "ofv" (view: the file is read) or "ofe" (edit).
	Mode string
	// Excel, Word and PowerPoint are the file types, lower case and without the dot, that open in each program.
	Excel, Word, PowerPoint []string
}

const (
	// officeLinkTTL is how long a link lasts: long enough for the question of the browser ("open this program?") to be
	// answered, short enough to be of no use to somebody who finds it in a log.
	officeLinkTTL = 10 * time.Minute
	// maxOfficeLinks bounds the links that exist at the same time; a person cannot make the program keep an endless list.
	maxOfficeLinks = 5000
)

// officeSchemes are the address schemes of the programs.
var officeSchemes = map[string]string{"excel": "ms-excel", "word": "ms-word", "powerpoint": "ms-powerpoint"}

// officeTypes are the types the files are sent as. Office finds the type of a file by its name and not by this, so a type that
// is not here is an octet stream; it is never a type that a browser shows (html, xml, svg), whatever the file is called.
var officeTypes = map[string]string{
	"xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	"xlsm": "application/vnd.ms-excel.sheet.macroEnabled.12",
	"xlsb": "application/vnd.ms-excel.sheet.binary.macroEnabled.12",
	"xls":  "application/vnd.ms-excel",
	"docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	"docm": "application/vnd.ms-word.document.macroEnabled.12",
	"doc":  "application/msword",
	"pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	"pptm": "application/vnd.ms-powerpoint.presentation.macroEnabled.12",
	"ppt":  "application/vnd.ms-powerpoint",
}

// officeKit is the opening of attachments in Office: the types that open in a program and the links that were made.
type officeKit struct {
	enabled bool
	mode    string
	program map[string]string // file type -> excel, word or powerpoint
	links   officeLinks
}

func newOfficeKit(o OfficeOptions, now func() time.Time) *officeKit {
	k := &officeKit{enabled: o.Enabled, mode: o.Mode, program: map[string]string{}, links: officeLinks{now: now}}
	if k.mode != "ofe" {
		k.mode = "ofv" // reading is the safe one
	}
	for prog, list := range map[string][]string{"excel": o.Excel, "word": o.Word, "powerpoint": o.PowerPoint} {
		for _, e := range list {
			if e = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e), ".")); e != "" {
				k.program[e] = prog
			}
		}
	}
	k.enabled = k.enabled && len(k.program) > 0
	return k
}

// programFor is the program a file opens in, by the type in its name: excel, word or powerpoint, or "" when it is
// downloaded.
func (k *officeKit) programFor(name string) string {
	if !k.enabled {
		return ""
	}
	return k.program[fileType(name)]
}

// fileType is the extension of a file name, lower case and without the dot.
func fileType(name string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(strings.ReplaceAll(name, `\`, "/")), "."))
}

// openWith says what a click on the name of an attachment that can be downloaded does (see attachmentDTO).
func (s *Server) openWith(id int64, pos int, name, download string) (open, openURL string) {
	if prog := s.office.programFor(name); prog != "" {
		return prog, s.base + "/api/message/" + strconv.FormatInt(id, 10) + "/attachment/" + strconv.Itoa(pos) + "/office"
	}
	if fileType(name) == "pdf" {
		return "pdf", download + "?inline=1"
	}
	return "", ""
}

// ---- the links ----

// officeLink is what a token stands for.
type officeLink struct {
	messageID int64
	position  int
	ee        string // who asked; empty when the page has no sign-in
	expires   time.Time
}

// officeLinks keeps the links that are good. A token is a random number that means nothing by itself, so there is nothing in
// it to read or to forge, and a link can be taken back; they live in memory, so a restart ends them all.
type officeLinks struct {
	mu  sync.Mutex
	m   map[string]officeLink
	now func() time.Time
}

// issue makes a token for a link. It fails when too many links are good already.
func (l *officeLinks) issue(link officeLink) (string, bool) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", false
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	now := l.now()
	link.expires = now.Add(officeLinkTTL)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.m == nil {
		l.m = map[string]officeLink{}
	}
	if len(l.m) >= maxOfficeLinks/2 { // sweep before it matters
		for t, e := range l.m {
			if !now.Before(e.expires) {
				delete(l.m, t)
			}
		}
	}
	if len(l.m) >= maxOfficeLinks {
		return "", false
	}
	l.m[token] = link
	return token, true
}

// lookup returns the link of a token that is still good.
func (l *officeLinks) lookup(token string) (officeLink, bool) {
	if token == "" || len(token) > 64 {
		return officeLink{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	link, ok := l.m[token]
	if ok && !l.now().Before(link.expires) {
		delete(l.m, token)
		return officeLink{}, false
	}
	return link, ok
}

// ---- the requests ----

type officeLinkDTO struct {
	// Launch is what goes in front of the address of the file for Office to open it: the scheme of the program and what to do
	// with the file ("ms-excel:ofv|u|").
	Launch string `json:"launch"`
	// Path is the address of the file on this site; the page makes it complete with the address it is shown at, which is the
	// one that the person reaches this program by.
	Path      string `json:"path"`
	Program   string `json:"program"`
	ExpiresIn int    `json:"expires_in"` // seconds
}

// officeLink makes a link for one attachment of a message the person may see. The attachment must be a type that opens in
// Office, and its file must be on this machine.
func (s *Server) officeLink(w http.ResponseWriter, r *http.Request, who access.Principal) {
	if !s.scriptRequest(w, r) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	pos, err2 := strconv.Atoi(r.PathValue("pos"))
	if err != nil || err2 != nil || id < 1 || pos < 1 {
		if !s.office.enabled {
			apiError(w, r, http.StatusNotFound, "not_found", "err.office_off")
			return
		}
		apiError(w, r, http.StatusBadRequest, "bad_request", "err.bad_attachment")
		return
	}
	number, _ := model.SplitID(id)
	files := s.files(number)
	if !s.office.enabled || files == nil {
		apiError(w, r, http.StatusNotFound, "not_found", "err.office_off")
		return
	}
	scope := who.Scope()
	if scope.Nothing() {
		apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_not_found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	refs, err := s.reader.MessageAttachments(ctx, id, scope) // empty for a message that is not theirs
	if err != nil {
		s.fail(w, r, who, "office link", err)
		return
	}
	for _, a := range refs {
		if a.Position != pos {
			continue
		}
		switch {
		case a.UID == "":
			apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_not_saved")
			return
		case !hasFile(files, a.UID):
			apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_file_missing")
			return
		}
		prog := s.office.programFor(a.FileName)
		if prog == "" {
			apiError(w, r, http.StatusBadRequest, "bad_request", "err.office_type")
			return
		}
		token, ok := s.office.links.issue(officeLink{messageID: id, position: pos, ee: who.EE})
		if !ok {
			apiError(w, r, http.StatusServiceUnavailable, "unavailable", "err.office_busy")
			return
		}
		s.log.Info("attachment link made", "ee", who.EE, "message_id", id, "position", pos, "program", prog)
		writeJSON(w, http.StatusOK, officeLinkDTO{
			Launch:    officeSchemes[prog] + ":" + s.office.mode + "|u|",
			Path:      s.base + "/office/" + token + "/" + url.PathEscape(downloadName(a.FileName)),
			Program:   prog,
			ExpiresIn: int(officeLinkTTL / time.Second),
		})
		return
	}
	apiError(w, r, http.StatusNotFound, "not_found", "err.attachment_not_found")
}

func hasFile(files AttachmentOpener, uid string) bool {
	_, there := files.Size(uid)
	return there
}

// plainNotFound answers a request for a link that is not good. The program that asks is Office and not the page, so there is
// nothing to translate; and it does not say which part was wrong.
func plainNotFound(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	_, _ = io.WriteString(w, "not found\n")
}

// officeFile sends the file of a link to the program that asks for it (Office, which has no session). The token is the
// permission, and it is checked again against the account of the person it was made for: an account that was switched off
// since, or a message that is no longer theirs, ends the link.
func (s *Server) officeFile(w http.ResponseWriter, r *http.Request) {
	link, ok := s.office.links.lookup(r.PathValue("token"))
	if !ok || !s.office.enabled {
		plainNotFound(w)
		return
	}
	number, _ := model.SplitID(link.messageID)
	files := s.files(number)
	if files == nil {
		plainNotFound(w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	who := access.Principal{Admin: true} // the page without a sign-in serves the owner
	if s.auth != nil {
		p, err := s.auth.PrincipalFor(ctx, link.ee)
		switch {
		case errors.Is(err, access.ErrNoAccount):
			s.log.Info("an attachment link is refused: the account is not active any more", "ee", link.ee)
			plainNotFound(w)
			return
		case err != nil:
			s.log.Warn("an attachment link cannot be checked: the accounts cannot be read", "error", err)
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		who = p
	}
	refs, err := s.reader.MessageAttachments(ctx, link.messageID, who.Scope())
	if err != nil {
		s.logFailure(r, who, "office file", err)
		http.Error(w, "failed", http.StatusInternalServerError)
		return
	}
	for _, a := range refs {
		if a.Position != link.position {
			continue
		}
		if a.UID == "" || s.office.programFor(a.FileName) == "" {
			break
		}
		f, err := files.File(a.UID)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				s.logFailure(r, who, "office file", err)
			}
			break
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			s.logFailure(r, who, "office file", err)
			break
		}
		h := w.Header()
		ct := officeTypes[fileType(a.FileName)]
		if ct == "" {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "private, no-store")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox") // a browser that is sent here shows nothing
		if r.Method == http.MethodGet && r.Header.Get("Range") == "" {
			s.log.Info("attachment sent to Office", "ee", who.EE, "message_id", link.messageID, "position", link.position)
		}
		http.ServeContent(w, r, "", fi.ModTime(), f)
		return
	}
	plainNotFound(w)
}

// logFailure logs a failure of a request that has no person to name in the answer.
func (s *Server) logFailure(r *http.Request, who access.Principal, what string, err error) {
	if r.Context().Err() == nil {
		s.log.Error("web request failed", "what", what, "ee", who.EE, "error", err)
	}
}

// ---- PDF files ----

// looksLikePDF reports whether the file starts like a PDF, which is "%PDF-" within its first kilobyte. It leaves the file
// at its start. A file that only has the name of one is not shown by the browser as one.
func looksLikePDF(f *os.File) bool {
	head := make([]byte, 1024)
	n, _ := io.ReadFull(f, head)
	_, err := f.Seek(0, io.SeekStart)
	return err == nil && bytes.Contains(head[:n], []byte("%PDF-"))
}
