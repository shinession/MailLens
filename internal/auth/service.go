// Package auth is the sign-in of the search page: an account and a password, which the Dash application checks, or the
// Windows single sign-on; the sessions; the limits of failed attempts; and the guards that keep everybody else out. It
// answers "who is this", never "what may they see": that is internal/access, which the guards ask for every request.
//
// The design is the one of the sister project dash_go (its sign-in, session and limit code), without the hand-over
// link of the Dash application: maillens is a page of its own and links to no other application.
package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"maillens/internal/access"
	"maillens/internal/i18n"
)

// RequestedWith is the value of the X-Requested-With header that the script of the page sends with its requests. A
// browser does not add the header to a cross-site form post, which is what makes it a check.
const RequestedWith = "maillens"

// User is the authenticated person behind a session: who signed in, not what they may see.
type User struct {
	EE   string
	Name string
}

// Settings configure the Service.
type Settings struct {
	BasePath   string // e.g. /maillens, empty when the page is served at the root
	CookieName string
	SessionTTL time.Duration
	Log        *slog.Logger
	Now        func() time.Time // tests only

	// Directory checks the accounts of the Dash application: the password, and who an employee code is.
	Directory Directory
	// Authorizer is the table of accounts. A person it does not know as active gets no session and loses the one they
	// have; it also says whether they are the owner of the mailbox. Required.
	Authorizer Authorizer
	// PasswordLogin lets the login page ask for an account and a password (needs Directory).
	PasswordLogin bool
	// SSO is the Windows single sign-on service; nil switches that sign-in off (needs Directory).
	SSO SSOSource
	// SSORequireSameIP refuses a Windows sign-in whose result was recorded for another address than the one that
	// started it. It is what stops a sign-in being forced on a victim.
	SSORequireSameIP bool
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix
	// LocalAddrs lists the addresses of the computer that runs maillens; nil means those of its network interfaces.
	// It is only asked for a Windows sign-in that started from a loopback address (see sameBrowser), and exists so
	// that tests do not depend on the computer they run on.
	LocalAddrs func() []netip.Addr

	// Sessions persists authenticated sessions (default: in the memory of the process; NewRedisSessions for Redis).
	Sessions SessionStore
	// SSOFlows persists pending Windows sign-ins (default: memory; NewRedisSSOFlows).
	SSOFlows SSOFlowStore
	// Throttles tracks failed password logins (default: memory; NewRedisThrottles).
	Throttles ThrottleStore
}

// Service handles the sign-in (the password and the Windows sign-in), the sessions and the guards of the requests.
type Service struct {
	sessions SessionStore
	set      Settings
	limits   ThrottleStore
	flows    SSOFlowStore
}

// NewService returns a Service. Defaults: cookie maillens_session, 24 hour sliding sessions, stores in memory.
func NewService(set Settings) *Service {
	if set.CookieName == "" {
		set.CookieName = "maillens_session"
	}
	if set.SessionTTL <= 0 {
		set.SessionTTL = 24 * time.Hour
	}
	if set.Log == nil {
		set.Log = slog.Default()
	}
	if set.Now == nil {
		set.Now = time.Now
	}
	sessions := set.Sessions
	if sessions == nil {
		sessions = NewMemorySessions(set.Now)
	}
	flows := set.SSOFlows
	if flows == nil {
		flows = NewMemorySSOFlows()
	}
	limits := set.Throttles
	if limits == nil {
		limits = NewMemoryThrottles(set.Now)
	}
	return &Service{sessions: sessions, set: set, limits: limits, flows: flows}
}

// Mount registers the sign-in routes below {base}/auth.
func (s *Service) Mount(mux *http.ServeMux) {
	base := s.set.BasePath + "/auth"
	mux.HandleFunc("POST "+base+"/logout", s.handleLogout)
	mux.HandleFunc("POST "+base+"/login", s.handleLogin)
	mux.HandleFunc("POST "+base+"/sso/start", s.handleSSOStart)
	mux.HandleFunc("POST "+base+"/sso/poll", s.handleSSOPoll)
}

// PasswordEnabled reports whether the login page asks for an account and a password.
func (s *Service) PasswordEnabled() bool { return s.set.Directory != nil && s.set.PasswordLogin }

// SSOEnabled reports whether the login page offers the Windows sign-in.
func (s *Service) SSOEnabled() bool { return s.set.Directory != nil && s.set.SSO != nil }

// LoginPath is the address of the login page, with the page to come back to.
func (s *Service) LoginPath(next string) string {
	p := s.set.BasePath + "/login"
	if next != "" {
		p += "?next=" + url.QueryEscape(next)
	}
	return p
}

// loginPathWith is LoginPath with one more query parameter (the reason the person is sent to the login page).
func (s *Service) loginPathWith(next, key, value string) string {
	q := url.Values{}
	if next != "" {
		q.Set("next", next)
	}
	q.Set(key, value)
	return s.set.BasePath + "/login?" + q.Encode()
}

// ClientIP is the address of the browser (see clientIP).
func (s *Service) ClientIP(r *http.Request) string { return clientIP(r, s.set.TrustedProxies) }

// admit asks the table of accounts whether the person may use the page. ErrNoAccess: the table holds no active account
// of them. ErrUnavailable: the table cannot be read, which is not an answer.
func (s *Service) admit(ctx context.Context, id Identity) (access.Principal, error) {
	p, err := s.set.Authorizer.Resolve(ctx, id.EE)
	switch {
	case err == nil:
		return p, nil
	case errors.Is(err, access.ErrNoAccount):
		return access.Principal{}, ErrNoAccess
	default:
		return access.Principal{}, errors.Join(ErrUnavailable, err)
	}
}

// IssueSession creates a session in the session store and returns its cookie value (used by tests across packages).
func (s *Service) IssueSession(ctx context.Context, u User) (string, error) {
	return s.sessions.Create(ctx, u, s.set.SessionTTL)
}

// startSession stores a fresh session in the session store and sets the session cookie. A session that the browser
// already held is ended: signing in again must not leave the old one valid until it runs out.
func (s *Service) startSession(w http.ResponseWriter, r *http.Request, id Identity) error {
	sid, err := s.sessions.Create(r.Context(), User{EE: id.EE, Name: id.Name}, s.set.SessionTTL)
	if err != nil {
		return err
	}
	if old, err := r.Cookie(s.set.CookieName); err == nil && old.Value != "" && old.Value != sid {
		if _, _, delErr := s.sessions.Delete(r.Context(), old.Value); delErr != nil {
			s.set.Log.Warn("the session the browser held could not be ended at a new sign-in", "error", delErr)
		}
	}
	s.setSessionCookie(w, r, sid)
	return nil
}

func (s *Service) setSessionCookie(w http.ResponseWriter, r *http.Request, sid string) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.set.CookieName,
		Value:    sid,
		Path:     s.cookiePath(),
		MaxAge:   int(s.set.SessionTTL.Seconds()),
		HttpOnly: true,
		Secure:   IsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Service) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: s.set.CookieName, Value: "", Path: s.cookiePath(), MaxAge: -1, HttpOnly: true, Secure: IsHTTPS(r), SameSite: http.SameSiteLaxMode})
}

// handleLogout ends the session of maillens: it removes the session from the session store and clears the browser
// cookie. The login of the Dash application in the browser is a different thing and stays as it is.
func (s *Service) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !s.guard(w, r) {
		return
	}
	if cookie, err := r.Cookie(s.set.CookieName); err == nil && cookie.Value != "" {
		u, ok, delErr := s.sessions.Delete(r.Context(), cookie.Value)
		if delErr != nil {
			s.set.Log.Warn("session delete failed on logout", "error", delErr)
		} else if ok {
			s.set.Log.Info("logout", "ee", u.EE)
		}
	}
	s.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) sessionWithID(r *http.Request) (User, string, bool) {
	cookie, err := r.Cookie(s.set.CookieName)
	if err != nil || cookie.Value == "" {
		return User{}, "", false
	}
	u, ok, err := s.sessions.GetAndRefresh(r.Context(), cookie.Value, s.set.SessionTTL)
	if err != nil {
		s.set.Log.Warn("session store lookup failed", "error", err)
		return User{}, "", false
	}
	if !ok {
		return User{}, "", false
	}
	return u, cookie.Value, true
}

// Session returns the person of the session cookie of the request, refreshing the server-side sliding TTL when valid.
// It says nothing about what the person may see: use Require, RequirePage or Principal for that.
func (s *Service) Session(r *http.Request) (User, bool) {
	u, _, ok := s.sessionWithID(r)
	return u, ok
}

// outcome is how far a request got.
type outcome int

const (
	signedIn    outcome = iota // a session of an account that the table holds as active
	noSession                  // no session, or one that ran out
	noAccount                  // a session of an account that is not active (any more): the session is ended
	unavailable                // the table of accounts cannot be read: no answer, so no access
)

// principal finds who is asking: the session, then the table of accounts, which is asked for every request so that a
// deactivated account or a changed address counts at once (within the time the account cache remembers).
func (s *Service) principal(r *http.Request) (access.Principal, string, outcome) {
	u, sid, ok := s.sessionWithID(r)
	if !ok {
		return access.Principal{}, "", noSession
	}
	p, err := s.set.Authorizer.Resolve(r.Context(), u.EE)
	switch {
	case err == nil:
		return p, sid, signedIn
	case errors.Is(err, access.ErrNoAccount):
		if _, _, delErr := s.sessions.Delete(r.Context(), sid); delErr != nil {
			s.set.Log.Warn("session delete failed for an account that is not active", "error", delErr)
		}
		s.set.Log.Warn("session ended: the account is not active", "ee", u.EE)
		return access.Principal{}, sid, noAccount
	default:
		s.set.Log.Warn("the table of accounts cannot be read", "error", err)
		return access.Principal{}, sid, unavailable
	}
}

// Principal returns who is asking and refreshes the session cookie. It is for pages that look at the session without
// being guarded by it (the login page sends somebody who is signed in on to where they wanted to go).
func (s *Service) Principal(w http.ResponseWriter, r *http.Request) (access.Principal, bool) {
	p, sid, out := s.principal(r)
	if out != signedIn {
		return access.Principal{}, false
	}
	s.setSessionCookie(w, r, sid)
	return p, true
}

// Require guards the JSON interface and the downloads: a request without a session, or from an account that is not
// active, gets a JSON error and nothing else. Unsafe methods must also carry the X-Requested-With header (browsers do
// not add it to cross-site form posts) and must come from this site (sameOrigin); the routes behind it only read, so
// that is a second lock on a door that is shut. The person is put into the context of the request for the handler
// (access.PrincipalFrom).
func (s *Service) Require(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, sid, out := s.principal(r)
		switch out {
		case noSession:
			s.apiError(w, r, http.StatusUnauthorized, "login_required", "err.login_required")
			return
		case noAccount:
			s.clearSessionCookie(w, r)
			s.apiError(w, r, http.StatusUnauthorized, "no_access", "err.no_access")
			return
		case unavailable:
			s.apiError(w, r, http.StatusServiceUnavailable, "unavailable", "err.unavailable")
			return
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if r.Header.Get("X-Requested-With") != RequestedWith || !sameOrigin(r) {
				s.apiError(w, r, http.StatusForbidden, "forbidden", "err.forbidden")
				return
			}
		}
		s.setSessionCookie(w, r, sid)
		next.ServeHTTP(w, r.WithContext(access.WithPrincipal(r.Context(), p)))
	})
}

// RequirePage guards a page of the browser: somebody without a session is sent to the login page and comes back to the
// page after signing in. The person is put into the context of the request.
func (s *Service) RequirePage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, sid, out := s.principal(r)
		switch out {
		case noSession:
			http.Redirect(w, r, s.LoginPath(r.URL.RequestURI()), http.StatusSeeOther)
			return
		case noAccount:
			s.clearSessionCookie(w, r)
			http.Redirect(w, r, s.loginPathWith(s.SafeNext(r.URL.RequestURI()), "error", "no_access"), http.StatusSeeOther)
			return
		case unavailable:
			http.Error(w, i18n.T(r.Context(), "err.unavailable", nil), http.StatusServiceUnavailable)
			return
		}
		s.setSessionCookie(w, r, sid)
		next.ServeHTTP(w, r.WithContext(access.WithPrincipal(r.Context(), p)))
	})
}

func (s *Service) cookiePath() string {
	if s.set.BasePath == "" {
		return "/"
	}
	return s.set.BasePath + "/"
}

// SafeNext only accepts local paths below the base path, so a link with a next parameter cannot be used as an open
// redirect. Anything else becomes the start page.
func (s *Service) SafeNext(next string) string { return SafeNext(s.set.BasePath, next) }

// SafeNext is the check of Service.SafeNext for a page that has no Service (the page without a sign-in). It looks at the
// text as it is written and at the path as the browser reads it: %2e is a dot, so /maillens/%2e%2e/other leaves the base
// path, and so does anything that the decoding turns into a double slash or a backslash.
func SafeNext(basePath, next string) string {
	def := basePath + "/"
	if next == "" || !strings.HasPrefix(next, def) || strings.Contains(next, "//") || strings.Contains(next, "..") || strings.Contains(next, "\\") || strings.ContainsAny(next, "\r\n") {
		return def
	}
	u, err := url.Parse(next)
	if err != nil || u.Host != "" || u.Scheme != "" || u.Opaque != "" || u.User != nil {
		return def
	}
	if p := u.Path; !strings.HasPrefix(p, def) || strings.Contains(p, "..") || strings.Contains(p, "//") || strings.Contains(p, "\\") || strings.ContainsAny(p, "\x00\r\n") {
		return def
	}
	return next
}

// IsHTTPS reports whether the browser reached the page over HTTPS: directly, or through a reverse proxy that says so in
// X-Forwarded-Proto. With several proxies the header holds one value for each, the outermost (the browser's) first, so
// only the first value counts. The header is believed from any peer on purpose: the only thing it can do is to make the
// cookie of that very request stricter (Secure), and a request that lies about it only locks its own cookie.
func IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(first), "https")
}
