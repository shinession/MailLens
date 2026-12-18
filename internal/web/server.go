// Package web is the search page: a small HTTP server with a JSON interface, the pages around it (login, search, user
// guide) and the frame they share (header, footer, light and dark theme, English and Chinese, page guide).
//
// There are two ways to run it. Without a sign-in (Options.Auth is nil) the index is open to whoever can reach the page,
// so the server only answers requests that were addressed to the loopback interface and acts as the owner of the mailbox.
// With a sign-in it can be opened to other computers, usually behind a reverse proxy: nobody gets anything without a
// session, the owner of the mailbox sees all mail, and every other person sees only the mail they are part of. That
// decision is made once per request (internal/access) and handed down as a model.Scope to every query: a handler never
// chooses between "all" and "some" on its own.
//
// The page only reads and never sends CORS headers.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"maillens/internal/access"
	"maillens/internal/accounts"
	"maillens/internal/auth"
	"maillens/internal/i18n"
	"maillens/internal/model"
	"maillens/internal/store"
	"maillens/internal/version"
)

//go:embed static templates
var embedded embed.FS

const (
	maxQueryChars = 500
	maxFieldChars = 300
	// maxPage is a sanity limit on the page number in the address, far above the last page of the indexes this program is
	// for (a million messages at 50 a page): the page jumps to the last page of the results, so it must be reachable.
	maxPage      = 20000
	viewMaxBytes = 1 << 20 // the message view shows at most this much of a body
)

// AttachmentOpener gives access to the saved attachment files (internal/attach implements it).
type AttachmentOpener interface {
	File(uid string) (*os.File, error)
	Size(uid string) (int64, bool)
}

// Options configure the page.
type Options struct {
	Reader   store.Reader
	Log      *slog.Logger
	PageSize int // results per page

	// Version is shown in the footer; it also makes a browser fetch the scripts again after an upgrade. Default: the
	// version of the program.
	Version string
	// BasePath is the address prefix when a reverse proxy serves the page below a path, for example "/maillens", or ""
	// for the root. The proxy keeps the prefix: the program answers below it.
	BasePath string
	// Auth is the sign-in; nil serves the page without one, to the loopback interface only.
	Auth *auth.Service
	// AllowedHosts are the host names that are answered when there is a sign-in; empty answers to any. Without a
	// sign-in only loopback names are answered, whatever this says.
	AllowedHosts []string
	// PhotoURLTemplate is where the pictures of people are ({ee_code} is replaced), an address on this host. Empty shows
	// the initials only.
	PhotoURLTemplate string

	// People finds the employee codes behind e-mail addresses, for the photos of the people of a message; nil: the photos of
	// the senders and recipients are not shown (their initials are).
	People People
	// Files lets the page hand out the saved attachment files; nil: attachments cannot be downloaded here, and the
	// pictures inside a mail are not shown.
	Files AttachmentOpener
	// OpenMessage opens a message in a window of the Outlook of this computer. It gets the key of the data file that holds the
	// message and the entry id that Outlook knows it by, and returns source.ErrGone (the message is not there any more),
	// source.ErrNoStore (the data file is not open in Outlook) or ErrOutlookUnavailable (Outlook is not running). nil: the
	// page has no button for it.
	OpenMessage func(ctx context.Context, storeKey, entryID string) error
	// Office says which attachments open in Office (see office.go); it needs Files.
	Office OfficeOptions
	// Activity says what the background sync of this process is doing; nil: the page says nothing about a sync.
	Activity func() model.SyncActivity
	// Register, when set, makes the page one of the register of its database (docs/mailboxes.md): the Reader reads every
	// mailbox of it (pg.Multi), and the ids of the messages carry the number of their mailbox (model.GlobalID). nil: the
	// page of the one mailbox of this process.
	Register Register
	// FilesOf gives the attachment folder of a mailbox of the register, or nil when the page cannot use it; with a register
	// it is used instead of Files.
	FilesOf func(number int) AttachmentOpener
	// Accounts finds people for the dialog of a share, checks that a share goes to an active account, and names the people a
	// message is shared with (internal/accounts implements it). nil: a share can only go to everybody who signs in.
	Accounts Accounts
	// Client, when set, answers the interface of the client of maillens below <base>/api/client/ (internal/ingest): the clients
	// that sync a mailbox through this page. It checks its own token; the guard of the page (the Host, the headers) applies.
	Client http.Handler
	// Now is the clock; tests only.
	Now func() time.Time
}

// Register is the register of the database for a page that shows all its mailboxes.
type Register interface {
	// Mailboxes lists the mailboxes the page shows.
	Mailboxes(ctx context.Context) ([]model.Mailbox, error)
	// SetMode changes who besides the owner may see a mailbox; by is the employee code of the person who changed it.
	SetMode(ctx context.Context, number int, mode, by string) error
	// Home is the number of the mailbox of this process.
	Home() int

	// Share lets the people with the keys (addresses, or model.ShareEveryone) see the messages, which must be in mailboxes the
	// scope owns (else store.ErrOwnerOnly) whose index can hold shares (else pg.ErrSharesUnavailable); by is the employee
	// code of the person. It returns how many of the messages exist and how many shares are new.
	Share(ctx context.Context, scope model.Scope, ids []int64, keys []string, by string) (messages, added int64, err error)
	// Unshare takes the shares under the keys back from the messages, or all of their shares when keys is empty.
	Unshare(ctx context.Context, scope model.Scope, ids []int64, keys []string) (int64, error)
	// SharesOf lists the shares of a message of a mailbox the scope owns.
	SharesOf(ctx context.Context, scope model.Scope, id int64) ([]model.Share, error)
	// SharedMails lists the shared messages of the mailboxes the scope owns, the most recently shared first: the part of the
	// query (a key, a text), and how many the whole list holds.
	SharedMails(ctx context.Context, scope model.Scope, q model.SharedQuery) (model.SharedPage, error)
	// SharedWithMe lists the messages of the other mailboxes that their owners shared with the scope (its keys), the same way.
	SharedWithMe(ctx context.Context, scope model.Scope, q model.SharedQuery) (model.SharedPage, error)
	// ShareCounts says how many messages of the mailboxes the scope owns are shared under every key, and how many at all.
	ShareCounts(ctx context.Context, scope model.Scope) ([]model.ShareCount, int64, error)
	// UnshareAll takes back every share under the keys in the mailboxes the scope owns.
	UnshareAll(ctx context.Context, scope model.Scope, keys []string) (int64, error)

	// ShareMailbox shares the whole mailbox with the number, which the scope must own (else store.ErrOwnerOnly), with the
	// people whose addresses are the keys (pg.ErrTooManyReaders past model.MaxMailboxReaders); it returns how many are new.
	ShareMailbox(ctx context.Context, scope model.Scope, number int, keys []string, by string) (int64, error)
	// UnshareMailbox takes the whole mailbox back from the people, or from everybody when keys is empty.
	UnshareMailbox(ctx context.Context, scope model.Scope, number int, keys []string) (int64, error)
}

// Accounts finds people in the account table (see Options.Accounts).
type Accounts interface {
	FindPeople(ctx context.Context, text string, limit int) ([]accounts.Account, error)
	PeopleByEmail(ctx context.Context, emails []string) (map[string]accounts.Account, error)
}

// Server answers the pages and the JSON interface.
type Server struct {
	opt    Options
	reader store.Reader
	log    *slog.Logger
	base   string
	auth   *auth.Service
	hosts  map[string]bool
	mux    *http.ServeMux
	static fs.FS

	login, search, help, shares *page

	office *officeKit
	// notHere remembers the addresses of the owner that were found not to be this computer, so that the log says it once each
	notHere  sync.Map
	notHereN atomic.Int32

	status  ttlCache[model.Status]
	folders ttlCache[[]model.FolderCount]
	counts  ttlCache[int64]
	// shareGen counts the changes of shares made on this page: it is part of the keys of the caches of what people can see,
	// so that a share counts at once here (another page sees it when its cache runs out)
	shareGen atomic.Int64
}

// New builds the server.
func New(opt Options) (*Server, error) {
	if opt.Reader == nil {
		return nil, fmt.Errorf("web: a reader is required")
	}
	if opt.Log == nil {
		opt.Log = slog.Default()
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Version == "" {
		opt.Version = version.Version
	}
	if opt.PageSize < 1 {
		opt.PageSize = 25
	}
	opt.BasePath = strings.TrimRight(opt.BasePath, "/")
	s := &Server{opt: opt, reader: opt.Reader, log: opt.Log, base: opt.BasePath, auth: opt.Auth}
	s.status = ttlCache[model.Status]{ttl: 30 * time.Second, max: 8}
	s.folders = ttlCache[[]model.FolderCount]{ttl: 5 * time.Minute, max: 500}
	s.counts = ttlCache[int64]{ttl: 30 * time.Second, max: 500}
	s.office = newOfficeKit(opt.Office, opt.Now)
	if len(opt.AllowedHosts) > 0 {
		s.hosts = map[string]bool{}
		for _, h := range opt.AllowedHosts {
			s.hosts[strings.ToLower(strings.Trim(strings.TrimSpace(h), "[]"))] = true
		}
	}
	var err error
	if s.static, err = fs.Sub(embedded, "static"); err != nil {
		return nil, err
	}
	if err := s.parsePages(); err != nil {
		return nil, err
	}
	s.routes()
	return s, nil
}

// routes registers everything below the base path. What shows mail or the state of the index is behind a guard that
// puts the person who asks into the context of the request; what does not (the login page, the language switch and the
// files of the page itself) is open.
func (s *Server) routes() {
	b := s.base
	mux := http.NewServeMux()
	if b != "" {
		mux.HandleFunc("GET "+b, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, b+"/", http.StatusMovedPermanently) })
	}
	mux.Handle("GET "+b+"/static/", s.staticHandler())
	mux.HandleFunc("GET "+b+"/lang", s.handleLang)
	mux.HandleFunc("GET "+b+"/login", s.handleLogin)

	mux.Handle("GET "+b+"/{$}", s.guarded(s.searchPage, true))
	mux.Handle("GET "+b+"/help", s.guarded(s.helpPage, true))
	mux.Handle("GET "+b+"/api/search", s.guarded(s.apiSearch, false))
	mux.Handle("GET "+b+"/api/message/{id}", s.guarded(s.apiMessage, false))
	mux.Handle("GET "+b+"/api/message/{id}/html", s.guarded(s.messageHTML, false))
	mux.Handle("POST "+b+"/api/message/{id}/open", s.guarded(s.openMessage, false))
	mux.Handle("POST "+b+"/api/message/{id}/attachment/{pos}/office", s.guarded(s.officeLink, false))
	mux.Handle("GET "+b+"/api/status", s.guarded(s.apiStatus, false))
	mux.Handle("GET "+b+"/api/folders", s.guarded(s.apiFolders, false))
	mux.Handle("POST "+b+"/api/mailbox/{number}/mode", s.guarded(s.setMailboxMode, false))
	mux.Handle("GET "+b+"/shares", s.guarded(s.sharesPage, true))
	mux.Handle("GET "+b+"/api/shares", s.guarded(s.listShares, false))
	mux.Handle("POST "+b+"/api/shares", s.guarded(s.addShares, false))
	mux.Handle("POST "+b+"/api/shares/remove", s.guarded(s.removeShares, false))
	mux.Handle("POST "+b+"/api/shares/remove-all", s.guarded(s.removeAllShares, false))
	mux.Handle("GET "+b+"/api/shares/overview", s.guarded(s.sharesOverview, false))
	mux.Handle("GET "+b+"/api/shares/with-me", s.guarded(s.sharedWithMe, false))
	mux.Handle("POST "+b+"/api/mailbox/{number}/readers", s.guarded(s.addReaders, false))
	mux.Handle("POST "+b+"/api/mailbox/{number}/readers/remove", s.guarded(s.removeReaders, false))
	mux.Handle("GET "+b+"/api/people", s.guarded(s.findPeople, false))
	// a download is a link that the browser follows: somebody without a session is sent to the login page and comes back
	mux.Handle("GET "+b+"/attachment/{id}/{pos}", s.guarded(s.attachment, true))
	// Office fetches its file without a session: the token in the address is the permission (office.go)
	mux.HandleFunc("GET "+b+"/office/{token}/{name...}", s.officeFile)
	if s.opt.Client != nil {
		mux.Handle(b+"/api/client/", s.opt.Client)
	}
	if s.auth != nil {
		s.auth.Mount(mux)
	}
	s.mux = mux
}

// handler is a page or an interface that knows who asks.
type handler func(w http.ResponseWriter, r *http.Request, who access.Principal)

// guarded wraps h in the guard that finds out who asks. A page (page true) sends somebody without a session to the login
// page, an interface answers with a JSON error. Without a sign-in the person is the owner of the mailbox. A request that
// reaches h without a person (which only a wiring mistake can cause) is refused: there is no default that shows mail.
func (s *Server) guarded(h handler, page bool) http.Handler {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, ok := access.PrincipalFrom(r.Context())
		if !ok {
			s.log.Error("a request reached a handler without a person", "path", r.URL.Path)
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r, who)
	})
	switch {
	case s.auth == nil:
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			inner.ServeHTTP(w, r.WithContext(access.WithPrincipal(r.Context(), access.Principal{Admin: true})))
		})
	case page:
		return s.auth.RequirePage(inner)
	default:
		return s.auth.Require(inner)
	}
}

// Handler is the server behind the guard that checks the Host header, sets the security headers and finds the language.
func (s *Server) Handler() http.Handler {
	guarded := s.guard(i18n.Middleware(s.mux))
	health := s.base + HealthPath
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == health {
			s.health(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

// HealthPath is the health route below the base path. The launcher of the automatic update asks it whether a new
// program serves and is the version it should be.
const HealthPath = "/api/health"

// health says that the process serves, and its version: nothing else, so it needs no sign-in, and it is outside the
// check of the Host header (the launcher asks it at the address of the port, whatever names web.allowed_hosts lists).
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "version": s.opt.Version})
}

// contentSecurityPolicy lets the page load its scripts, styles, images and data from itself only, and nothing inline.
const contentSecurityPolicy = "default-src 'self'; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

// hostAllowed decides by the Host header. Without a sign-in only a loopback name or address is accepted: a page of
// another site that makes the browser resolve its own name to 127.0.0.1 still sends its own name. With a sign-in the
// configured names are accepted (any name when there are none).
func (s *Server) hostAllowed(hostport string) bool {
	host := hostOf(hostport)
	if s.auth == nil {
		return loopbackHost(host)
	}
	if s.hosts == nil {
		return true
	}
	return s.hosts[strings.ToLower(host)]
}

// hostOf is the host of a Host header, or "" when the header is no valid host (see auth.HostOf).
func hostOf(hostport string) string { return auth.HostOf(hostport) }

func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// staticType is the type of the files of the page. It is set here rather than found in the registry of the computer: a
// script that is served as text is not run when the response says nosniff.
func staticType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	}
	return ""
}

// staticHandler serves the files of the page. They hold nothing private and are needed before anybody has signed in.
func (s *Server) staticHandler() http.Handler {
	files := http.StripPrefix(s.base+"/static/", http.FileServerFS(s.static))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") { // no list of the files
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache") // the version in the address makes a new release reach the browser
		if t := staticType(r.URL.Path); t != "" {
			w.Header().Set("Content-Type", t)
		}
		files.ServeHTTP(w, r)
	})
}

// ttlCache keeps answers for a while, one per key (the scope of the person who asked): the answer for the owner is not
// the answer for somebody else.
type ttlCache[T any] struct {
	mu  sync.Mutex
	ttl time.Duration
	max int
	m   map[string]cacheEntry[T]
}

type cacheEntry[T any] struct {
	at time.Time
	v  T
}

// get returns the cached value of key when it is younger than the lifetime, or loads it. Two requests may load at the
// same time; the database is not asked while the lock is held.
func (c *ttlCache[T]) get(key string, now time.Time, load func() (T, error)) (T, error) {
	c.mu.Lock()
	if e, ok := c.m[key]; ok && now.Sub(e.at) < c.ttl {
		c.mu.Unlock()
		return e.v, nil
	}
	c.mu.Unlock()
	v, err := load()
	if err != nil {
		var zero T
		return zero, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]cacheEntry[T]{}
	}
	if _, there := c.m[key]; !there && len(c.m) >= c.max {
		for k, e := range c.m { // drop what is stale; when everything is fresh and there is no room, start again
			if now.Sub(e.at) >= c.ttl {
				delete(c.m, k)
			}
		}
		if len(c.m) >= c.max {
			clear(c.m)
		}
	}
	c.m[key] = cacheEntry[T]{at: now, v: v}
	return v, nil
}

// Listen opens the address of the page. It is a step of its own so that a port that cannot be used is reported at
// once: before the address is announced, and before "run" starts a sync that may take hours.
func Listen(addr string) (net.Listener, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%w (does another program use the port? change web.listen in the config)", err)
	}
	return ln, nil
}

// NewHTTPServer is the http.Server of the page, with its time limits.
func NewHTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 2 * time.Minute,
	}
}

// Serve runs the server on ln until ctx ends.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, log *slog.Logger) error {
	srv := NewHTTPServer(h)
	errc := make(chan error, 1)
	go func() {
		log.Info("the search page is open", "listen", ln.Addr().String())
		errc <- srv.Serve(ln)
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
		return nil
	}
}
