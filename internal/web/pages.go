package web

import (
	"bytes"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"maillens/internal/access"
	"maillens/internal/auth"
	"maillens/internal/i18n"
)

// pageSpec describes a page of the shell.
type pageSpec struct {
	titleKey string // catalog key of the title of the browser tab
	// styles and scripts are the addresses of the files of the page, after those of the shell.
	styles, scripts []string
	// clientPrefixes are the key prefixes of the catalog the script of the page needs ("ui." is always sent). Texts
	// whose key starts with anything else stay on the server.
	clientPrefixes []string
	// helpHref is the address of the user guide for this page (the book in the header); empty hides the button.
	helpHref string
	// guide shows the guide button in the header (the step-by-step tour of the page) and loads tour.js.
	guide bool
	// tourAutoKey starts the tour once, on the first visit of this browser to the page.
	tourAutoKey string
}

// page is a page of the shell with the template of its content.
type page struct {
	s    *Server
	spec pageSpec
	tmpl *template.Template
}

// parsePages parses the templates: the layout, and for every page the template that defines its "content".
func (s *Server) parsePages() error {
	layout, err := template.ParseFS(embedded, "templates/layout.html")
	if err != nil {
		return fmt.Errorf("web: parse the layout: %w", err)
	}
	mk := func(spec pageSpec, file string) (*page, error) {
		t, err := layout.Clone()
		if err != nil {
			return nil, err
		}
		if t, err = t.ParseFS(embedded, "templates/"+file); err != nil {
			return nil, fmt.Errorf("web: parse %s: %w", file, err)
		}
		if t.Lookup("content") == nil {
			return nil, fmt.Errorf("web: %s must define the template \"content\"", file)
		}
		return &page{s: s, spec: spec, tmpl: t}, nil
	}
	b := s.base
	if s.login, err = mk(pageSpec{titleKey: "login.title", scripts: []string{b + "/static/login.js"}, clientPrefixes: []string{"login."}}, "login.html"); err != nil {
		return err
	}
	if s.search, err = mk(pageSpec{
		titleKey: "search.title", styles: []string{b + "/static/search.css"}, scripts: []string{b + "/static/search.js"},
		clientPrefixes: []string{"search.", "msg.", "status.", "share."}, helpHref: b + "/help", guide: true, tourAutoKey: "search",
	}, "search.html"); err != nil {
		return err
	}
	if s.help, err = mk(pageSpec{titleKey: "ui.help_title", helpHref: b + "/help", guide: true}, "help.html"); err != nil {
		return err
	}
	if s.shares, err = mk(pageSpec{
		titleKey: "share.page_title", styles: []string{b + "/static/search.css", b + "/static/shares.css"}, scripts: []string{b + "/static/shares.js"},
		clientPrefixes: []string{"share.", "search.no_subject", "search.error", "status.mode_"}, helpHref: b + "/help#shares",
	}, "shares.html"); err != nil {
		return err
	}
	return nil
}

// render writes the page. The answer is never cached: it shows who is signed in and what they may see.
func (p *page) render(w http.ResponseWriter, r *http.Request, status int, who *access.Principal, data any) {
	v := p.s.newView(r, p.spec, who, data)
	var buf bytes.Buffer
	if err := p.tmpl.ExecuteTemplate(&buf, "layout", v); err != nil {
		p.s.log.Error("render a page", "path", r.URL.Path, "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}

// view is the dot of every template.
type view struct {
	Lang          string
	IsZh          bool
	Base          string
	AssetVer      string
	FooterYears   string // "2026", and "2026-<this year>" from the year after
	Title         string
	HelpHref      string
	Guide         bool
	TourAutoKey   string
	Styles        []string
	Scripts       []string
	I18n          map[string]string
	PhotoTemplate string
	User          *userView
	Data          any

	lang       i18n.Lang
	requestURI string
}

type userView struct {
	EE, Name, Initials string
}

type iconRef struct {
	Base, Name string
}

func (s *Server) newView(r *http.Request, spec pageSpec, who *access.Principal, data any) *view {
	lang := i18n.LangOf(r.Context())
	std := i18n.Std()
	years := "2026" // the year the page was made
	if year := s.opt.Now().Year(); year > 2026 {
		years += "-" + strconv.Itoa(year)
	}
	v := &view{
		Lang: string(lang), IsZh: lang == i18n.ZH, Base: s.base, AssetVer: s.opt.Version, FooterYears: years,
		Title:    std.T(lang, spec.titleKey, nil) + " · MailLens",
		HelpHref: spec.helpHref, Guide: spec.guide, TourAutoKey: spec.tourAutoKey,
		Styles: spec.styles, Scripts: spec.scripts, PhotoTemplate: s.opt.PhotoURLTemplate, Data: data,
		lang: lang, requestURI: r.URL.RequestURI(),
		I18n: std.Subset(lang, append([]string{"ui."}, spec.clientPrefixes...)...),
	}
	if who != nil && who.EE != "" { // the page without a sign-in has nobody to show
		v.User = &userView{EE: who.EE, Name: who.Name, Initials: initials(who.Name)}
	}
	return v
}

// Tour emits the data-tour attributes that tour.js reads for one step of the page guide: the step key and its
// translated title (<key>.title) and text (<key>.text). A page without a guide gets none.
func (v *view) Tour(key string) template.HTMLAttr {
	if !v.Guide {
		return ""
	}
	std := i18n.Std()
	return template.HTMLAttr(` data-tour="` + template.HTMLEscapeString(key) +
		`" data-tour-title="` + template.HTMLEscapeString(std.T(v.lang, key+".title", nil)) +
		`" data-tour-text="` + template.HTMLEscapeString(std.T(v.lang, key+".text", nil)) + `"`)
}

// T translates a key into the language of the request. The optional arguments are name and value pairs for the
// {name} placeholders: {{.T "ui.footer_copy" "years" .FooterYears "version" .AssetVer}}.
func (v *view) T(key string, kv ...any) string {
	var p i18n.P
	if len(kv) > 0 {
		p = i18n.P{}
		for i := 0; i+1 < len(kv); i += 2 {
			if name, ok := kv[i].(string); ok {
				p[name] = kv[i+1]
			}
		}
	}
	return i18n.Std().T(v.lang, key, p)
}

// Icon names a symbol of the sprite for the template "icon".
func (v *view) Icon(name string) iconRef { return iconRef{Base: v.Base, Name: name} }

// LangHref is the link of the language switch: it sets the language and comes back to this page.
func (v *view) LangHref(code string) string {
	return v.Base + "/lang?set=" + url.QueryEscape(code) + "&next=" + url.QueryEscape(v.requestURI)
}

// initials are the first letters of the first two words of a name.
func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		out = append(out, []rune(w)[0])
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return strings.ToUpper(string(out))
}

func (s *Server) cookiePath() string {
	if s.base == "" {
		return "/"
	}
	return s.base + "/"
}

// handleLang remembers the language the person picked and goes back to the page the switch was on. A request that the
// browser marks as cross-site (a link or an image on another site) changes nothing: the language is the person's own
// choice, made on this page.
func (s *Server) handleLang(w http.ResponseWriter, r *http.Request) {
	if l, ok := i18n.Parse(r.URL.Query().Get("set")); ok && r.Header.Get("Sec-Fetch-Site") != "cross-site" {
		http.SetCookie(w, i18n.Cookie(l, s.cookiePath(), auth.IsHTTPS(r)))
	}
	http.Redirect(w, r, auth.SafeNext(s.base, r.URL.Query().Get("next")), http.StatusSeeOther)
}

// loginData is what the login page needs.
type loginData struct {
	Password bool
	SSO      bool
	Next     string
	Notice   *notice
}

// Any reports whether the page offers a way to sign in at all.
func (d loginData) Any() bool { return d.Password || d.SSO }

type notice struct {
	Kind string // "info", "warn" or "err"
	Text string
}

// handleLogin shows the login page. A person who is signed in already goes on to where they wanted to be. A page that has
// no sign-in has no login page either.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if s.auth == nil {
		http.Redirect(w, r, s.base+"/", http.StatusSeeOther)
		return
	}
	q := r.URL.Query()
	next := auth.SafeNext(s.base, q.Get("next"))
	if q.Get("signed_out") == "" {
		if _, ok := s.auth.Principal(w, r); ok {
			http.Redirect(w, r, next, http.StatusSeeOther)
			return
		}
	}
	data := loginData{Password: s.auth.PasswordEnabled(), SSO: s.auth.SSOEnabled(), Next: next}
	lang := i18n.LangOf(r.Context())
	say := func(kind, key string) { data.Notice = &notice{Kind: kind, Text: i18n.Std().T(lang, key, nil)} }
	switch {
	case q.Get("signed_out") != "":
		say("info", "login.signed_out")
	case q.Get("expired") != "":
		say("warn", "login.expired")
	default:
		switch q.Get("error") {
		case "no_access":
			say("err", "login.no_access")
		case "unavailable":
			say("err", "login.unavailable")
		}
	}
	s.login.render(w, r, http.StatusOK, nil, data)
}

// searchData is what the search page needs to know about the person.
type searchData struct {
	Owner     bool // the owner of the mailbox: sees all mail and the state of the index
	NoAddress bool // somebody else whose account has no e-mail address: there is nothing to show them
	// Register says that the page shows the mailboxes of a register: a person without an address still sees what is shared
	// with everybody. Shares says that the person may share mail here (canShare).
	Register bool
	Shares   bool
}

func (s *Server) searchPage(w http.ResponseWriter, r *http.Request, who access.Principal) {
	s.search.render(w, r, http.StatusOK, &who, searchData{
		Owner: who.Admin, NoAddress: !who.Admin && !who.HasAddress(),
		Register: s.opt.Register != nil, Shares: s.canShare(r.Context(), who),
	})
}

func (s *Server) helpPage(w http.ResponseWriter, r *http.Request, who access.Principal) {
	s.help.render(w, r, http.StatusOK, &who, nil)
}
