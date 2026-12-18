package ingest

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"maillens/internal/access"
	"maillens/internal/attach"
	"maillens/internal/auth"
	"maillens/internal/config"
	"maillens/internal/hook"
	"maillens/internal/model"
	"maillens/internal/store"
	"maillens/internal/store/pg"
)

// Register is the register of the page's database as the interface needs it (pg.Multi implements it).
type Register interface {
	Mailboxes(ctx context.Context) ([]model.Mailbox, error)
	Refresh()
}

// Config is what the page side of the interface is made of.
type Config struct {
	BasePath string
	Home     *pg.DB   // the index of the page's own mailbox: its connections reach every schema of the database
	Register Register // the register the pages show; refreshed when a client registers its mailbox
	Clients  config.Clients
	Sync     config.Sync        // how a client syncs (Policy)
	Attach   config.Attachments // what a client saves (Policy), and the free space the page keeps for itself
	// Resolve says who an employee code is (an active account, and its address); access.ErrNoAccount when it is none.
	Resolve func(ctx context.Context, ee string) (access.Principal, error)
	// Session is the person of the session cookie of a request (the sign-in of the page), for the request that trades a
	// session for a token.
	Session  func(w http.ResponseWriter, r *http.Request) (access.Principal, bool)
	Password bool // the page signs in with an account and a password
	SSO      bool // the page has the Windows sign-in
	Version  string
	// Program is the file of the program the page offers its clients (the program of the page itself); nil: none.
	Program func() (string, error)
	// Mail is the mail server of the page that sends the notices of unread mail of the clients that ask it to
	// (clients.notices with a complete smtp section); nil: the page sends none. MailFrom is the address they come from.
	Mail     hook.Sender
	MailFrom string
	Log      *slog.Logger
	Now      func() time.Time // tests only
}

// LeaseTime is how long a lease of the sync lock lasts after the last request that used it.
const LeaseTime = 3 * time.Minute

// Server is the page side of the interface.
type Server struct {
	cfg Config
	mux *http.ServeMux

	mu       sync.Mutex
	leases   map[string]*lease
	tokens   map[string]tokenEntry // by the SHA-256 of the token: who it is, for a short while
	touched  map[int64]time.Time   // when a client was last written down as seen
	dbs      map[string]*pg.DB     // the index of a schema
	migrated map[string]bool       // schemas this process brought up to date
	dirs     map[string]*attach.Dir
	program  programSum
	tests    map[int64][]time.Time // the test mails of a client in the last hour
	stop     chan struct{}
	stopped  sync.Once
}

type lease struct {
	id      string
	kind    string // leaseSync or leaseNotice: a lease opens only the requests of its own lock
	schema  string
	client  int64
	release func()
	expires time.Time
}

// The kinds of lease: the sync lock of an index (store operations and uploads), and the lock of its notice of unread mail.
const (
	leaseSync   = "sync"
	leaseNotice = "notice"
)

type tokenEntry struct {
	rec   pg.ClientRecord
	until time.Time
}

type programSum struct {
	path, sum string
	size      int64
	mod       time.Time
}

// tokenCacheTime is how long a token is believed without a look at the register: a token that is taken back counts
// within this time on another page (at once on the page that took it back).
const tokenCacheTime = 30 * time.Second

// New makes the page side of the interface and starts the clock that ends the leases nobody uses any more. Close stops it.
func New(cfg Config) *Server {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	s := &Server{cfg: cfg, leases: map[string]*lease{}, tokens: map[string]tokenEntry{}, touched: map[int64]time.Time{},
		dbs: map[string]*pg.DB{}, migrated: map[string]bool{}, dirs: map[string]*attach.Dir{}, tests: map[int64][]time.Time{},
		stop: make(chan struct{})}
	p := strings.TrimRight(cfg.BasePath, "/") + strings.TrimSuffix(Path, "/")
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+p+"/hello", s.hello)
	mux.HandleFunc("POST "+p+"/token", s.token)
	mux.HandleFunc("POST "+p+"/token/revoke", s.withClient(s.revoke))
	mux.HandleFunc("GET "+p+"/mailbox", s.withClient(s.getMailbox))
	mux.HandleFunc("POST "+p+"/mailbox", s.withClient(s.postMailbox))
	mux.HandleFunc("POST "+p+"/store/{op}", s.withClient(s.storeOp))
	mux.HandleFunc("POST "+p+"/notice/{op}", s.withClient(s.noticeOp))
	mux.HandleFunc("GET "+p+"/space", s.withClient(s.space))
	mux.HandleFunc("HEAD "+p+"/files/{uid}", s.withClient(s.hasFile))
	mux.HandleFunc("PUT "+p+"/files/{uid}", s.withClient(s.putFile))
	mux.HandleFunc("GET "+p+"/program", s.withClient(s.programFile))
	s.mux = mux
	go s.janitor()
	return s
}

// Handler answers the requests below <base>/api/client/.
func (s *Server) Handler() http.Handler { return s.mux }

// Close ends every lease (the locks of the indexes go back) and stops the clock of the leases.
func (s *Server) Close() {
	s.stopped.Do(func() { close(s.stop) })
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, l := range s.leases {
		l.release()
		delete(s.leases, id)
	}
}

func (s *Server) janitor() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.endLeases(func(l *lease) bool { return s.cfg.Now().After(l.expires) })
		}
	}
}

// endLeases ends the leases for which drop says so.
func (s *Server) endLeases(drop func(*lease) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, l := range s.leases {
		if drop(l) {
			l.release()
			delete(s.leases, id)
			s.cfg.Log.Info("the lease of a client ended", "kind", l.kind, "schema", l.schema, "client", l.client)
		}
	}
}

// ---- answers ---------------------------------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, r *http.Request, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/json; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	if len(b) > 32<<10 && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		w.WriteHeader(status)
		zw := gzip.NewWriter(w)
		_, _ = zw.Write(b)
		_ = zw.Close()
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func fail(w http.ResponseWriter, r *http.Request, code, text string) {
	writeJSON(w, r, StatusOf(code), Error{Error: text, Code: code})
}

// errBadRequest marks a request that cannot be read.
var errBadRequest = errors.New("the request cannot be read")

// failed answers for an error of a store operation: the errors the engine acts on keep their meaning on the other side.
func (s *Server) failed(w http.ResponseWriter, r *http.Request, c caller, what string, err error) {
	var mm *store.MailboxMismatch
	switch {
	case errors.Is(err, errBadRequest):
		fail(w, r, CodeBadRequest, err.Error())
	case errors.As(err, &mm):
		writeJSON(w, r, StatusOf(CodeMismatch), Error{Error: err.Error(), Code: CodeMismatch, Bound: mm.Bound, Got: mm.Got})
	case errors.Is(err, store.ErrNotFound):
		fail(w, r, CodeNotFound, err.Error())
	case errors.Is(err, store.ErrLocked):
		fail(w, r, CodeLocked, err.Error())
	case r.Context().Err() != nil:
		return // the client went away
	default:
		s.cfg.Log.Error("a request of a client failed", "what", what, "ee", c.p.EE, "schema", c.schema, "error", err)
		fail(w, r, CodeFailed, "the request failed on the page; its log says why")
	}
}

// readBody reads the body of a request, unpacked when it is gzip, up to max bytes (packed and unpacked).
func readBody(w http.ResponseWriter, r *http.Request, max int64) ([]byte, error) {
	var in io.Reader = http.MaxBytesReader(w, r.Body, max)
	if r.Header.Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(in)
		if err != nil {
			return nil, errBadRequest
		}
		defer zr.Close()
		in = zr
	}
	b, err := io.ReadAll(io.LimitReader(in, 4*max+1))
	if err != nil || int64(len(b)) > 4*max {
		return nil, errBadRequest
	}
	return b, nil
}

func decode(b []byte, v any) error {
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%w: %v", errBadRequest, err)
	}
	return nil
}

// maxRequest is the largest request of the interface: an upload or a batch of messages.
func (s *Server) maxRequest() int64 { return int64(s.cfg.Clients.MaxUploadMB)<<20 + 1<<20 }

// ---- who asks ----------------------------------------------------------------------------------------------------

// caller is a client that showed a token: its record, the account it signed in as, and the schema of its mailbox.
type caller struct {
	rec    pg.ClientRecord
	p      access.Principal
	schema string
}

// withClient lets only a client with a token that holds through: of an active account that is allowed to sync a mailbox.
func (s *Server) withClient(h func(http.ResponseWriter, *http.Request, caller)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.Clients.Enabled {
			fail(w, r, CodeOff, "this page accepts no clients (clients.enabled)")
			return
		}
		c, ok := s.authorize(w, r)
		if !ok {
			return
		}
		h(w, r, c)
	}
}

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) (caller, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	token = strings.TrimSpace(token)
	if !ok || token == "" {
		fail(w, r, CodeUnauthorized, "sign in again")
		return caller{}, false
	}
	key := hex.EncodeToString(sha256sum(token))
	now := s.cfg.Now()
	s.mu.Lock()
	e, cached := s.tokens[key]
	s.mu.Unlock()
	if !cached || now.After(e.until) {
		rec, found, err := s.cfg.Home.ClientOfToken(r.Context(), token, time.Duration(s.cfg.Clients.TokenDays)*24*time.Hour)
		if err != nil {
			s.cfg.Log.Error("the sign-ins of the clients cannot be read", "error", err)
			fail(w, r, CodeFailed, "the page cannot check the sign-in")
			return caller{}, false
		}
		if !found {
			fail(w, r, CodeUnauthorized, "the sign-in of this client ended: sign in again")
			return caller{}, false
		}
		e = tokenEntry{rec: rec, until: now.Add(tokenCacheTime)}
		s.mu.Lock()
		s.tokens[key] = e
		s.mu.Unlock()
	}
	p, err := s.cfg.Resolve(r.Context(), e.rec.EE)
	switch {
	case errors.Is(err, access.ErrNoAccount):
		fail(w, r, CodeUnauthorized, "the account is not active")
		return caller{}, false
	case err != nil:
		s.cfg.Log.Warn("the table of accounts cannot be read", "error", err)
		fail(w, r, CodeFailed, "the page cannot check the account")
		return caller{}, false
	}
	schema := s.cfg.Clients.SchemaOf(p.EE)
	if !s.cfg.Clients.Allows(p.EE) || schema == "" {
		fail(w, r, CodeNotAllowed, "this account may not sync a mailbox with the client")
		return caller{}, false
	}
	s.seen(r.Context(), e.rec)
	return caller{rec: e.rec, p: p, schema: schema}, true
}

func sha256sum(s string) []byte {
	h := sha256.Sum256([]byte(s))
	return h[:]
}

// seen writes down that a client is used, at most every ten minutes: a token that is used does not end.
func (s *Server) seen(ctx context.Context, rec pg.ClientRecord) {
	now := s.cfg.Now()
	s.mu.Lock()
	last := s.touched[rec.ID]
	if now.Sub(last) < 10*time.Minute {
		s.mu.Unlock()
		return
	}
	s.touched[rec.ID] = now
	s.mu.Unlock()
	if err := s.cfg.Home.TouchClient(ctx, rec.ID, rec.Host, rec.Version); err != nil {
		s.cfg.Log.Warn("the use of a client could not be written down", "error", err)
	}
}

// index is the index of a schema, on the connections of the page.
func (s *Server) index(schema string) (*pg.DB, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.dbs[schema]; d != nil {
		return d, nil
	}
	d, err := s.cfg.Home.WithSchema(schema)
	if err != nil {
		return nil, err
	}
	s.dbs[schema] = d
	return d, nil
}

// ---- before a sign-in ----------------------------------------------------------------------------------------------

func (s *Server) hello(w http.ResponseWriter, r *http.Request) {
	c := s.cfg.Clients
	writeJSON(w, r, http.StatusOK, Hello{
		API: APIVersion, Version: s.cfg.Version, Clients: c.Enabled, Password: s.cfg.Password, SSO: s.cfg.SSO,
		Server: c.Enabled && c.AttachmentsDir != "", Notices: c.Enabled && s.cfg.Mail != nil,
	})
}

// token trades the session of a person who signed in on the page (as a browser does: password or Windows sign-in) for a
// token of a client. It must come from a program that sends the header of the page's script, like any request that
// changes something with a session.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	var req TokenRequest
	body, readErr := readBody(w, r, 8<<10)
	if !s.cfg.Clients.Enabled {
		fail(w, r, CodeOff, "this page accepts no clients (clients.enabled)")
		return
	}
	if r.Header.Get("X-Requested-With") != auth.RequestedWith {
		fail(w, r, CodeBadRequest, "the request lacks the header of a client")
		return
	}
	p, ok := s.cfg.Session(w, r)
	if !ok {
		fail(w, r, CodeUnauthorized, "sign in first")
		return
	}
	if readErr != nil || decode(body, &req) != nil {
		fail(w, r, CodeBadRequest, "the request cannot be read")
		return
	}
	schema := s.cfg.Clients.SchemaOf(p.EE)
	if !s.cfg.Clients.Allows(p.EE) || schema == "" {
		s.cfg.Log.Warn("a client was refused: the account may not sync a mailbox with the client (clients.allowed)", "ee", p.EE)
		fail(w, r, CodeNotAllowed, "this account may not sync a mailbox with the client")
		return
	}
	token, err := s.cfg.Home.IssueClientToken(r.Context(), p.EE, req.Host, req.Version)
	if err != nil {
		s.cfg.Log.Error("the sign-in of a client cannot be recorded", "ee", p.EE, "error", err)
		fail(w, r, CodeFailed, "the page cannot record the sign-in")
		return
	}
	s.cfg.Log.Info("a client signed in", "ee", p.EE, "host", oneLine(req.Host, 100), "version", oneLine(req.Version, 40))
	writeJSON(w, r, http.StatusOK, TokenAnswer{Token: token, EE: p.EE, Name: p.Name, Email: p.Email, Schema: schema})
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	for len(s) > n || !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
		if len(s) > n {
			s = s[:n]
		}
	}
	return s
}

// revoke ends the sign-in of the client that asks (it signs out), and its lease.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request, c caller) {
	if err := s.cfg.Home.RevokeClient(r.Context(), c.rec.ID); err != nil {
		s.failed(w, r, c, "sign out", err)
		return
	}
	s.mu.Lock()
	for k, e := range s.tokens {
		if e.rec.ID == c.rec.ID {
			delete(s.tokens, k)
		}
	}
	s.mu.Unlock()
	s.endLeases(func(l *lease) bool { return l.client == c.rec.ID })
	s.cfg.Log.Info("a client signed out", "ee", c.p.EE, "host", c.rec.Host)
	writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
}

// ---- the mailbox -------------------------------------------------------------------------------------------------------

func (s *Server) policy() Policy {
	sy, a := s.cfg.Sync, s.cfg.Attach
	return Policy{
		IntervalMinutes: sy.IntervalMinutes, PauseMS: sy.PauseMS, BodyMaxChars: sy.BodyMaxChars, BatchSize: sy.BatchSize,
		MirrorDeletions: sy.MirrorDeletions, MassDeletePercent: sy.MassDeletePercent, MassDeleteMin: sy.MassDeleteMin,
		SkipDuplicates: sy.SkipDuplicates, Incremental: sy.Incremental, WatermarkOverlapMinutes: sy.WatermarkOverlapMinutes,
		FullScanHours: sy.FullScanHours, CheckFolderCounts: sy.CheckFolderCounts,
		SkipTypes: append([]string(nil), a.SkipTypes...), MaxSizeMB: a.MaxSizeMB, MinFreeMB: a.MinFreeMB, SliceMinutes: a.SliceMinutes,
		MaxUploadMB: s.cfg.Clients.MaxUploadMB,
	}
}

// serverFolder is the folder of the page that holds the attachments a client of the schema uploads.
func (s *Server) serverFolder(schema string) string {
	if s.cfg.Clients.AttachmentsDir == "" {
		return ""
	}
	return filepath.Join(s.cfg.Clients.AttachmentsDir, schema)
}

// mailboxOf describes the mailbox of a schema from the register.
func (s *Server) mailboxOf(ctx context.Context, schema string) (Mailbox, error) {
	rows, err := s.cfg.Home.RegisteredMailboxes(ctx)
	if err != nil {
		return Mailbox{}, err
	}
	out := Mailbox{Schema: schema, Policy: s.policy()}
	for _, b := range rows {
		if b.Schema != schema {
			continue
		}
		out.Exists, out.Number, out.Name, out.Mode = true, b.Number, b.Name, b.Mode
		switch dir := b.AttachmentsDir; {
		case dir == "":
			out.Attachments = AttachNone
		case s.serverFolder(schema) != "" && strings.EqualFold(filepath.Clean(dir), filepath.Clean(s.serverFolder(schema))):
			out.Attachments = AttachServer
		default:
			out.Attachments, out.Folder = AttachFolder, dir
		}
	}
	return out, nil
}

func (s *Server) getMailbox(w http.ResponseWriter, r *http.Request, c caller) {
	box, err := s.mailboxOf(r.Context(), c.schema)
	if err != nil {
		s.failed(w, r, c, "mailbox", err)
		return
	}
	writeJSON(w, r, http.StatusOK, box)
}

// postMailbox sets the mailbox of the person up: the schema (made and brought up to date by the page, which has the right
// to), its row in the register with the address of the account as its owner, the place of its attachments, and the mode
// the person chose. It is asked at every start of the client, so the register says which computer syncs it and with
// which version.
func (s *Server) postMailbox(w http.ResponseWriter, r *http.Request, c caller) {
	var req MailboxRequest
	body, err := readBody(w, r, 16<<10)
	if err == nil {
		err = decode(body, &req)
	}
	if err != nil {
		fail(w, r, CodeBadRequest, "the request cannot be read")
		return
	}
	req.Name, req.Folder = oneLine(req.Name, 100), strings.TrimSpace(req.Folder)
	if req.Name == "" {
		req.Name = c.p.Name
	}
	if req.Mode != model.MailboxShared && req.Mode != model.MailboxPrivate {
		fail(w, r, CodeBadRequest, "the mode must be shared or private")
		return
	}
	if !model.ValidAddress(c.p.Email) {
		fail(w, r, CodeBadRequest, "the account has no e-mail address: the pages could not tell that the mailbox is yours")
		return
	}
	dir := ""
	switch req.Attachments {
	case AttachServer:
		if dir = s.serverFolder(c.schema); dir == "" {
			fail(w, r, CodeNoServer, "this page keeps no attachments of clients (clients.attachments_dir)")
			return
		}
		if _, err := s.folder(c.schema); err != nil {
			s.failed(w, r, c, "the attachment folder of a client", err)
			return
		}
	case AttachFolder:
		// The pages read the files of the mailbox from this folder: only a share (\\server\share\...) means the same thing to
		// them as to the client, and a path of a disk would make a page read a folder of its own computer. Empty: the client keeps
		// the files where the pages cannot reach them, and they are listed without a download.
		if len(req.Folder) > 400 || strings.ContainsAny(req.Folder, "\x00\r\n") || (req.Folder != "" && !isShare(req.Folder)) {
			fail(w, r, CodeBadRequest, "the folder for the pages must be a share (\\\\server\\share\\...)")
			return
		}
		dir = req.Folder
	case AttachNone:
	default:
		fail(w, r, CodeBadRequest, "attachments must be server, folder or none")
		return
	}
	db, err := s.index(c.schema)
	if err != nil {
		s.failed(w, r, c, "mailbox", err)
		return
	}
	if !s.isMigrated(c.schema) {
		if err := db.Migrate(r.Context()); err != nil {
			s.failed(w, r, c, "make the index of a client", err)
			return
		}
		s.setMigrated(c.schema)
	}
	box, err := db.Register(r.Context(), pg.Registration{
		Name: req.Name, OwnerEmail: c.p.Email, Mode: req.Mode, AttachmentsDir: dir, Host: oneLine(req.Host, 100), Version: oneLine(req.Version, 40),
	})
	if err != nil {
		s.failed(w, r, c, "register the mailbox of a client", err)
		return
	}
	if box.Mode != req.Mode {
		if err := s.cfg.Home.SetMailboxMode(r.Context(), box.Number, req.Mode, c.p.EE); err != nil {
			s.failed(w, r, c, "the mode of the mailbox of a client", err)
			return
		}
	}
	if s.cfg.Register != nil {
		s.cfg.Register.Refresh()
	}
	if err := s.cfg.Home.TouchClient(r.Context(), c.rec.ID, oneLine(req.Host, 100), oneLine(req.Version, 40)); err != nil {
		s.cfg.Log.Warn("the use of a client could not be written down", "error", err)
	}
	s.cfg.Log.Info("a client set its mailbox up", "ee", c.p.EE, "schema", c.schema, "number", box.Number, "mode", req.Mode,
		"attachments", req.Attachments, "host", oneLine(req.Host, 100), "version", oneLine(req.Version, 40))
	out, err := s.mailboxOf(r.Context(), c.schema)
	if err != nil {
		s.failed(w, r, c, "mailbox", err)
		return
	}
	writeJSON(w, r, http.StatusOK, out)
}

func (s *Server) isMigrated(schema string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.migrated[schema]
}

func (s *Server) setMigrated(schema string) {
	s.mu.Lock()
	s.migrated[schema] = true
	s.mu.Unlock()
}

// ---- the store operations --------------------------------------------------------------------------------------------

func (s *Server) storeOp(w http.ResponseWriter, r *http.Request, c caller) {
	op := r.PathValue("op")
	body, err := readBody(w, r, s.maxRequest())
	if err != nil {
		fail(w, r, CodeTooLarge, "the request is too large or cannot be read")
		return
	}
	db, ok := s.readyIndex(w, r, c, op)
	if !ok {
		return
	}
	if op == OpLock {
		s.lock(w, r, c, db)
		return
	}
	l, ok := s.leaseOf(r, c, leaseSync)
	if !ok {
		fail(w, r, CodeLease, "the lease of the sync lock ended: take the lock again")
		return
	}
	switch op {
	case OpRenew:
		writeJSON(w, r, http.StatusOK, LeaseAnswer{Lease: l.id, Seconds: int(LeaseTime / time.Second)})
		return
	case OpUnlock:
		s.endLeases(func(x *lease) bool { return x.id == l.id })
		writeJSON(w, r, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	res, err := run(r.Context(), db, op, body)
	if err != nil {
		s.failed(w, r, c, op, err)
		return
	}
	writeJSON(w, r, http.StatusOK, res)
}

// readyIndex is the index of the client's schema for a request that reads or writes it. Once per schema and process it
// checks that the mailbox is in the register (the client set it up) and brings its index up to date (also after the page
// was restarted or updated).
func (s *Server) readyIndex(w http.ResponseWriter, r *http.Request, c caller, what string) (*pg.DB, bool) {
	db, err := s.index(c.schema)
	if err != nil {
		s.failed(w, r, c, what, err)
		return nil, false
	}
	if s.isMigrated(c.schema) {
		return db, true
	}
	box, err := s.mailboxOf(r.Context(), c.schema)
	if err != nil {
		s.failed(w, r, c, what, err)
		return nil, false
	}
	if !box.Exists {
		fail(w, r, CodeNoMailbox, "set the mailbox up first")
		return nil, false
	}
	if err := db.Migrate(r.Context()); err != nil {
		s.failed(w, r, c, "bring the index of a client up to date", err)
		return nil, false
	}
	s.setMigrated(c.schema)
	return db, true
}

// lock takes the sync lock of the index for the client: a lease that it keeps by using it.
func (s *Server) lock(w http.ResponseWriter, r *http.Request, c caller, db *pg.DB) {
	s.grant(w, r, c, leaseSync, OpLock, func(ctx context.Context) (func(), error) { return db.Lock(ctx) })
}

// grant takes a lock of the index for the client with take, and hands it out as a lease of the kind, which the client keeps
// by using it.
func (s *Server) grant(w http.ResponseWriter, r *http.Request, c caller, kind, what string, take func(context.Context) (func(), error)) {
	// a lease of the schema that ran out gives the lock back now, not at the next round of the janitor
	now := s.cfg.Now()
	s.endLeases(func(l *lease) bool { return l.schema == c.schema && l.kind == kind && now.After(l.expires) })
	release, err := take(r.Context())
	if err != nil {
		s.failed(w, r, c, what, err)
		return
	}
	id, err := randomHex(16)
	if err != nil {
		release()
		s.failed(w, r, c, what, err)
		return
	}
	s.mu.Lock()
	s.leases[id] = &lease{id: id, kind: kind, schema: c.schema, client: c.rec.ID, release: release, expires: s.cfg.Now().Add(LeaseTime)}
	s.mu.Unlock()
	writeJSON(w, r, http.StatusOK, LeaseAnswer{Lease: id, Seconds: int(LeaseTime / time.Second)})
}

// leaseOf is the lease of the request, when it is one of the kind and of the client's schema that holds; it is renewed.
func (s *Server) leaseOf(r *http.Request, c caller, kind string) (*lease, bool) {
	id := r.Header.Get(LeaseHeader)
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.leases[id]
	if !ok || l.kind != kind || l.schema != c.schema || s.cfg.Now().After(l.expires) {
		return nil, false
	}
	l.expires = s.cfg.Now().Add(LeaseTime)
	return l, true
}

// run is one store operation on the index of the client: the method of store.Writer with the same name.
func run(ctx context.Context, db store.Writer, op string, body []byte) (any, error) {
	ok := map[string]bool{"ok": true}
	switch op {
	case OpBindMailbox:
		var a BindArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.BindMailbox(ctx, a.MailboxKey, a.Bind)
	case OpKnown, OpFolderCounts, OpScanStates, OpPendingAttachments, OpPendingRecipients, OpPendingContent:
		var a StoreArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		switch op {
		case OpKnown:
			return db.Known(ctx, a.StoreKey)
		case OpFolderCounts:
			return db.FolderCounts(ctx, a.StoreKey)
		case OpScanStates:
			return db.ScanStates(ctx, a.StoreKey)
		case OpPendingAttachments:
			return db.PendingAttachments(ctx, a.StoreKey, a.Retry)
		case OpPendingRecipients:
			return db.PendingRecipients(ctx, a.StoreKey)
		default:
			return db.PendingContent(ctx, a.StoreKey, a.Retry)
		}
	case OpUpsert:
		var a []model.Message
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.Upsert(ctx, a)
	case OpUpdateMeta:
		var a []model.MetaUpdate
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.UpdateMeta(ctx, a)
	case OpUpdateSenders:
		var a []model.SenderUpdate
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.UpdateSenders(ctx, a)
	case OpMove:
		var a []model.MoveUpdate
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.Move(ctx, a)
	case OpDelete:
		var a []int64
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.Delete(ctx, a)
	case OpRecordRun:
		var a model.RunRecord
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.RecordRun(ctx, a)
	case OpSaveScanStates:
		var a SaveScanStatesArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.SaveScanStates(ctx, a.StoreKey, a.States, a.Forget)
	case OpHeldElsewhere:
		var a HeldElsewhereArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return db.HeldElsewhere(ctx, a.StoreKey, a.Items)
	case OpHeldAsTwin:
		var a HeldAsTwinArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return db.HeldAsTwin(ctx, a.StoreKey, a.Items)
	case OpSaveAttachments:
		var a SaveAttachmentsArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.SaveAttachments(ctx, a.MessageID, a.Rows)
	case OpSaveRecipients:
		var a SaveRecipientsArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.SaveRecipients(ctx, a.MessageID, a.Update)
	case OpSaveContent:
		var a SaveContentArgs
		if err := decode(body, &a); err != nil {
			return nil, err
		}
		return ok, db.SaveContent(ctx, a.MessageID, a.Update)
	}
	return nil, fmt.Errorf("%w: no operation %q", errBadRequest, op)
}

// ---- the attachment files ------------------------------------------------------------------------------------------------

// folder is the attachment folder of the page for a schema, made when needed.
func (s *Server) folder(schema string) (*attach.Dir, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.dirs[schema]; d != nil {
		return d, nil
	}
	root := s.serverFolder(schema)
	if root == "" {
		return nil, errNoServer
	}
	d, err := attach.Open(root)
	if err != nil {
		return nil, err
	}
	s.dirs[schema] = d
	return d, nil
}

var errNoServer = errors.New("the page keeps no attachments of clients")

// filesOf is the attachment folder of the client, or an answer that says why there is none.
func (s *Server) filesOf(w http.ResponseWriter, r *http.Request, c caller) (*attach.Dir, bool) {
	d, err := s.folder(c.schema)
	switch {
	case errors.Is(err, errNoServer):
		fail(w, r, CodeNoServer, err.Error())
		return nil, false
	case err != nil:
		s.failed(w, r, c, "the attachment folder of a client", err)
		return nil, false
	}
	return d, true
}

func (s *Server) space(w http.ResponseWriter, r *http.Request, c caller) {
	d, ok := s.filesOf(w, r, c)
	if !ok {
		return
	}
	free, err := d.FreeBytes()
	if err != nil {
		free = -1
	}
	writeJSON(w, r, http.StatusOK, Space{Free: free})
}

// hasFile says whether the folder holds the file: 200 with its size in Content-Length, else 404.
func (s *Server) hasFile(w http.ResponseWriter, r *http.Request, c caller) {
	uid := r.PathValue("uid")
	if !attach.ValidUID(uid) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	d, ok := s.filesOf(w, r, c)
	if !ok {
		return
	}
	size, found := d.Size(uid)
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Length", fmt.Sprint(size))
	w.WriteHeader(http.StatusOK)
}

// putFile takes a file the client saved from Outlook: it goes to the staging folder, its MD5 is computed here, and it is
// kept only when it is the file the uid names. A sync uploads under its lease.
func (s *Server) putFile(w http.ResponseWriter, r *http.Request, c caller) {
	uid := r.PathValue("uid")
	if !attach.ValidUID(uid) {
		fail(w, r, CodeBadRequest, "not an attachment uid")
		return
	}
	if _, ok := s.leaseOf(r, c, leaseSync); !ok {
		fail(w, r, CodeLease, "the lease of the sync lock ended: take the lock again")
		return
	}
	max := int64(s.cfg.Clients.MaxUploadMB) << 20
	if r.ContentLength > max {
		fail(w, r, CodeTooLarge, "the file is larger than clients.max_upload_mb")
		return
	}
	d, ok := s.filesOf(w, r, c)
	if !ok {
		return
	}
	if min := int64(s.cfg.Attach.MinFreeMB) << 20; min > 0 {
		if free, err := d.FreeBytes(); err == nil && free-r.ContentLength < min {
			fail(w, r, CodeNoSpace, "the disk of the attachment folder of the page is nearly full")
			return
		}
	}
	tmp, err := d.TempPath()
	if err != nil {
		s.failed(w, r, c, "upload", err)
		return
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		s.failed(w, r, c, "upload", err)
		return
	}
	_, err = io.Copy(f, http.MaxBytesReader(w, r.Body, max))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		d.Discard(tmp)
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			fail(w, r, CodeTooLarge, "the file is larger than clients.max_upload_mb")
			return
		}
		s.failed(w, r, c, "upload", err)
		return
	}
	_, typ, _ := strings.Cut(uid, ".")
	st, err := d.Commit(tmp, typ)
	if err != nil {
		d.Discard(tmp)
		s.failed(w, r, c, "upload", err)
		return
	}
	if st.UID != uid {
		if st.New {
			_ = d.Remove(st.UID)
		}
		fail(w, r, CodeBadRequest, "the file is not the one its uid names")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"new": st.New, "size": st.Size})
}

// ---- the program -----------------------------------------------------------------------------------------------------

// programFile hands out the program of the page, for a client to update itself, with its version and SHA-256.
func (s *Server) programFile(w http.ResponseWriter, r *http.Request, c caller) {
	if s.cfg.Program == nil {
		fail(w, r, CodeNotFound, "this page offers no program")
		return
	}
	path, err := s.cfg.Program()
	if err != nil {
		s.failed(w, r, c, "program", err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		s.failed(w, r, c, "program", err)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		s.failed(w, r, c, "program", err)
		return
	}
	sum, err := s.programSum(path, fi, f)
	if err != nil {
		s.failed(w, r, c, "program", err)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		s.failed(w, r, c, "program", err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", fmt.Sprint(fi.Size()))
	h.Set(VersionHeader, s.cfg.Version)
	h.Set(SHA256Header, sum)
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func (s *Server) programSum(path string, fi os.FileInfo, f io.Reader) (string, error) {
	s.mu.Lock()
	p := s.program
	s.mu.Unlock()
	if p.path == path && p.size == fi.Size() && p.mod.Equal(fi.ModTime()) {
		return p.sum, nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	s.mu.Lock()
	s.program = programSum{path: path, sum: sum, size: fi.Size(), mod: fi.ModTime()}
	s.mu.Unlock()
	return sum, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// isShare says whether a path is one of a share of the network: \\server\share\..., never \\?\ or \\.\ (paths of this
// computer in another spelling).
func isShare(p string) bool {
	if !strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(p, `\\`), `\`)
	return len(parts) >= 2 && parts[0] != "" && parts[1] != "" && !strings.Contains(p, `..`)
}
