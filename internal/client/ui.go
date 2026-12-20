package client

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"
)

//go:embed ui
var uiFiles embed.FS

// The window of the client shows a page that the client serves itself, on the loopback interface, at a port of its own:
// only this computer reaches it, and only with the secret of this start of the program, which the window gets in the
// address it opens (/start?k=...) and keeps as a cookie. Another program of the person, or another person on the same
// computer, does not know the secret; a page of a site that makes the browser call the address sends no cookie (SameSite)
// and not the header that every change carries; and a name that a site makes point to this computer is not the address
// of the page (the Host is checked).

const (
	uiCookie = "maillens_client"
	uiHeader = "X-MailLens-Client"
)

// UI is the page of the window.
type UI struct {
	app    *App
	secret string
	ln     net.Listener
	srv    *http.Server
	host   string
}

// NewUI opens the page of the window on a free port of the loopback interface.
func NewUI(app *App) (*UI, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	u := &UI{app: app, secret: hex.EncodeToString(b[:]), ln: ln, host: ln.Addr().String()}
	u.srv = &http.Server{Handler: u.handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = u.srv.Serve(ln) }()
	return u, nil
}

// StartURL is the address the window opens: it carries the secret once.
func (u *UI) StartURL() string { return "http://" + u.host + "/start?k=" + u.secret }

// Close closes the page.
func (u *UI) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = u.srv.Shutdown(ctx)
}

func (u *UI) handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(uiFiles, "ui")
	files := http.FileServerFS(static)
	mux.HandleFunc("GET /start", u.start)
	mux.HandleFunc("GET /{$}", u.index)
	mux.Handle("GET /", files)
	mux.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { writeOK(w, u.app.State()) })
	mux.HandleFunc("POST /api/lang", u.post(func(r *http.Request) (any, error) {
		var b struct{ Lang string }
		if err := readJSON(r, &b); err != nil {
			return nil, err
		}
		u.app.SetLang(b.Lang)
		return nil, nil
	}))
	mux.HandleFunc("POST /api/look", u.post(func(r *http.Request) (any, error) {
		var b struct {
			Theme    string `json:"theme"`
			TextSize int    `json:"text_size"`
		}
		if err := readJSON(r, &b); err != nil {
			return nil, err
		}
		u.app.SetLook(b.Theme, b.TextSize)
		return nil, nil
	}))
	mux.HandleFunc("POST /api/notice/test", u.post(func(r *http.Request) (any, error) {
		var n NoticeChoice
		if err := readJSON(r, &n); err != nil {
			return nil, err
		}
		return nil, u.app.TestNotice(n)
	}))
	mux.HandleFunc("POST /api/server", u.post(func(r *http.Request) (any, error) {
		var b struct{ Server string }
		if err := readJSON(r, &b); err != nil {
			return nil, err
		}
		return nil, u.app.SetServer(b.Server)
	}))
	mux.HandleFunc("POST /api/login", u.post(func(r *http.Request) (any, error) {
		var b struct{ User, Password string }
		if err := readJSON(r, &b); err != nil {
			return nil, err
		}
		return nil, u.app.SignIn(b.User, b.Password)
	}))
	mux.HandleFunc("POST /api/sso/start", u.post(func(*http.Request) (any, error) { return nil, u.app.SSOStart() }))
	mux.HandleFunc("POST /api/sso/poll", u.post(func(*http.Request) (any, error) {
		st, err := u.app.SSOPoll()
		return map[string]string{"status": st}, err
	}))
	mux.HandleFunc("POST /api/sso/cancel", u.post(func(*http.Request) (any, error) { u.app.SSOCancel(); return nil, nil }))
	mux.HandleFunc("POST /api/outlook", u.post(func(*http.Request) (any, error) { return u.app.OutlookInfo() }))
	mux.HandleFunc("POST /api/start", u.post(func(r *http.Request) (any, error) {
		var c Choices
		if err := readJSON(r, &c); err != nil {
			return nil, err
		}
		return nil, u.app.StartSync(c)
	}))
	mux.HandleFunc("POST /api/sync", u.post(func(*http.Request) (any, error) { u.app.SyncNow(); return nil, nil }))
	mux.HandleFunc("POST /api/signout", u.post(func(*http.Request) (any, error) { u.app.SignOut(); return nil, nil }))
	mux.HandleFunc("POST /api/folder", u.post(func(*http.Request) (any, error) {
		p, err := u.app.PickFolder()
		return map[string]string{"path": p}, err
	}))
	mux.HandleFunc("POST /api/open-page", u.post(func(*http.Request) (any, error) { return nil, u.app.OpenPage() }))
	mux.HandleFunc("POST /api/update/check", u.post(func(*http.Request) (any, error) { return nil, u.app.CheckUpdate() }))
	mux.HandleFunc("POST /api/update", u.post(func(*http.Request) (any, error) { u.app.applyUpdate(); return nil, nil }))
	mux.HandleFunc("POST /api/hide", u.post(func(*http.Request) (any, error) { u.window(func(c UIControl) { c.Hide() }); return nil, nil }))
	mux.HandleFunc("POST /api/quit", u.post(func(*http.Request) (any, error) { u.window(func(c UIControl) { c.Quit() }); return nil, nil }))
	return u.guard(mux)
}

func (u *UI) window(f func(UIControl)) {
	u.app.mu.Lock()
	c := u.app.ui
	u.app.mu.Unlock()
	if c != nil {
		go f(c)
	}
}

// guard lets only the window through: the Host of the page, the secret, and the header of the script for a change.
func (u *UI) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Host != u.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/start" {
			next.ServeHTTP(w, r)
			return
		}
		c, err := r.Cookie(uiCookie)
		if err != nil || subtle.ConstantTimeCompare([]byte(c.Value), []byte(u.secret)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get(uiHeader) != "1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// index is the page with the look of the settings on its <html> (theme, size of the text, language), so that it shows
// in them from the first paint: the policy of the page lets no script or style run before app.js.
func (u *UI) index(w http.ResponseWriter, r *http.Request) {
	b, err := uiFiles.ReadFile("ui/index.html")
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	theme, size, lang := u.app.Look()
	attrs := fmt.Sprintf(` data-size="%d"`, size)
	if theme == "light" || theme == "dark" {
		attrs += ` data-theme="` + theme + `"`
	}
	if lang != "en" {
		lang = "zh"
	}
	page := strings.Replace(string(b), `<html lang="zh">`, `<html lang="`+lang+`"`+attrs+`>`, 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(page))
}

// start takes the secret from the address and keeps it as a cookie, then shows the page without it.
func (u *UI) start(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("k")), []byte(u.secret)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: uiCookie, Value: u.secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (u *UI) post(f func(*http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		out, err := f(r)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error(), "code": errorCode(err)})
			return
		}
		if out == nil {
			out = map[string]bool{"ok": true}
		}
		writeOK(w, out)
	}
}

func writeOK(w http.ResponseWriter, v any) { writeJSON(w, http.StatusOK, v) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10))
	if err := dec.Decode(v); err != nil {
		return errors.New("the request cannot be read")
	}
	return nil
}
