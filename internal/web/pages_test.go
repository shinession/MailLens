package web

import (
	"io/fs"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"testing"

	"maillens/internal/accounts"
	"maillens/internal/i18n"
)

// pageOf renders a page for somebody and returns the HTML.
func (e *env) pageOf(target, sid string, hdr ...string) string {
	e.t.Helper()
	rec := e.get(target, sid, hdr...)
	if rec.Code != http.StatusOK {
		e.t.Fatalf("%s: %d %s", target, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// pagesOfAllKinds are the pages with the person they are drawn for ("" is nobody): the login page, the search page for
// the owner and for somebody else, and the user guide.
func (e *env) pagesOfAllKinds() map[string]string {
	owner, una := e.session(eeOwner), e.session(eeUna)
	out := map[string]string{}
	for lang, cookie := range map[string]string{"en": "maillens_lang=en", "zh": "maillens_lang=zh"} {
		out["login/"+lang] = e.pageOf(base+"/login", "", "Cookie", cookie)
		out["search owner/"+lang] = e.pageOf(base+"/", owner, "Cookie", cookie+"; maillens_session="+owner)
		out["search person/"+lang] = e.pageOf(base+"/", una, "Cookie", cookie+"; maillens_session="+una)
		out["help/"+lang] = e.pageOf(base+"/help", una, "Cookie", cookie+"; maillens_session="+una)
	}
	return out
}

var (
	inlineScript = regexp.MustCompile(`(?is)<script\b([^>]*)>`)
	iframeTag    = regexp.MustCompile(`(?is)<iframe\b([^>]*)>`)
	frameSource  = regexp.MustCompile(`(?i)\ssrc(doc)?\s*=`)
	attrRe       = regexp.MustCompile(`(?i)\b(?:src|href)="([^"]*)"`)
)

func TestNoPageUsesInlineScriptOrStyleOrAnotherSite(t *testing.T) {
	e := newEnv(t, inbox())
	pages := e.pagesOfAllKinds()
	if len(pages) != 8 {
		t.Fatalf("%d pages", len(pages))
	}
	for name, html := range pages {
		for _, m := range inlineScript.FindAllStringSubmatch(html, -1) {
			attrs := m[1]
			if !strings.Contains(attrs, "src=") && !strings.Contains(attrs, `type="application/json"`) {
				t.Errorf("%s: a script that is not a file or data: <script%s>", name, attrs)
			}
		}
		for _, bad := range []string{"<style", " style=", "javascript:", "<object", "<embed", "<base "} {
			if strings.Contains(strings.ToLower(html), bad) {
				t.Errorf("%s contains %s", name, bad)
			}
		}
		// The one frame there is, on the search page, is the one that shows a message as it looked in Outlook. It is
		// sandboxed (no script, no origin of its own), is given its address by the script when a message is opened, and
		// no other page has a frame at all.
		frames := iframeTag.FindAllStringSubmatch(html, -1)
		if strings.HasPrefix(name, "search") != (len(frames) == 1) || (!strings.HasPrefix(name, "search") && len(frames) != 0) {
			t.Errorf("%s: %d frames", name, len(frames))
		}
		for _, f := range frames {
			attrs := f[1]
			if !strings.Contains(attrs, ` sandbox="allow-popups allow-popups-to-escape-sandbox"`) || strings.Contains(attrs, "allow-scripts") ||
				strings.Contains(attrs, "allow-same-origin") || frameSource.MatchString(attrs) || !strings.Contains(attrs, "hidden") {
				t.Errorf("%s: a frame that is not sandboxed, hidden and empty: <iframe%s>", name, attrs)
			}
		}
		if regexp.MustCompile(`(?i)\son[a-z]+\s*=`).MatchString(html) {
			t.Errorf("%s has an event attribute", name)
		}
		for _, m := range attrRe.FindAllStringSubmatch(html, -1) {
			if strings.HasPrefix(m[1], "http:") || strings.HasPrefix(m[1], "https:") || strings.HasPrefix(m[1], "//") {
				t.Errorf("%s refers to another site: %s", name, m[1])
			}
		}
	}
}

func TestEveryAddressOfThePageIsBelowTheBasePath(t *testing.T) {
	e := newEnv(t, inbox())
	for name, html := range e.pagesOfAllKinds() {
		for _, m := range attrRe.FindAllStringSubmatch(html, -1) {
			a := strings.ReplaceAll(m[1], "&amp;", "&")
			if strings.HasPrefix(a, "#") || strings.HasPrefix(a, "outlook:") {
				continue
			}
			if !strings.HasPrefix(a, base+"/") {
				t.Errorf("%s: %q is not below %s", name, a, base)
			}
		}
	}
	// at the root the same pages use root addresses
	h := newLocal(t, &fakeReader{})
	html := get(t, h, local, "/").Body.String()
	for _, want := range []string{`href="/static/shell.css?v=9.9.9"`, `src="/static/search.js?v=9.9.9"`, `href="/help"`, `<meta name="ml-base" content="">`} {
		if !strings.Contains(html, want) {
			t.Errorf("the page at the root lacks %s", want)
		}
	}
}

func TestEveryFileThePagesLoadIsServed(t *testing.T) {
	e := newEnv(t, inbox())
	seen := map[string]bool{}
	for name, html := range e.pagesOfAllKinds() {
		for _, m := range attrRe.FindAllStringSubmatch(html, -1) {
			a := m[1]
			if !strings.HasPrefix(a, base+"/static/") {
				continue
			}
			u, err := url.Parse(a)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(a, "favicon") && !strings.Contains(a, "logo") && !strings.Contains(a, "icons.svg") && u.Query().Get("v") != "9.9.9" {
				t.Errorf("%s: %s has no version in its address, so a browser could keep an old release", name, a)
			}
			seen[u.Path] = true
		}
	}
	for _, want := range []string{"shell.css", "shell.js", "theme-init.js", "tour.js", "login.js", "search.js", "search.css", "icons.svg", "favicon.svg", "logo.svg", "logo-dark.svg"} {
		if !seen[base+"/static/"+want] {
			t.Errorf("no page loads %s", want)
		}
	}
	for p := range seen {
		if rec := e.get(p, ""); rec.Code != 200 || rec.Body.Len() == 0 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
}

var (
	keyInTemplate = regexp.MustCompile(`\.T "([a-z_.]+)"`)
	tourInPage    = regexp.MustCompile(`\.Tour "([a-z_.]+)"`)
	keyInScript   = regexp.MustCompile(`'((?:ui|login|search|msg|status|share)\.[a-z_]+)'`)
)

func TestEveryTextTheFilesAskForIsInTheCatalogInBothLanguages(t *testing.T) {
	std := i18n.Std()
	has := func(where, key string) {
		t.Helper()
		for _, l := range i18n.Supported() {
			if m, ok := std.Message(l, key); !ok || strings.TrimSpace(m) == "" {
				t.Errorf("%s asks for %q, which %s lacks", where, key, l)
			}
		}
	}
	templates, _ := fs.Glob(embedded, "templates/*.html")
	if len(templates) != 5 {
		t.Fatalf("templates: %v", templates)
	}
	for _, f := range templates {
		b, _ := embedded.ReadFile(f)
		for _, m := range keyInTemplate.FindAllStringSubmatch(string(b), -1) {
			has(f, m[1])
		}
		for _, m := range tourInPage.FindAllStringSubmatch(string(b), -1) {
			has(f, m[1]+".title")
			has(f, m[1]+".text")
		}
	}
	// the script of a page may only ask for what the server sends to that page
	sent := map[string][]string{
		"static/search.js": {"ui.", "search.", "msg.", "status.", "share."},
		"static/shares.js": {"ui.", "share.", "search.no_subject", "search.error", "status.mode_"},
		"static/login.js":  {"ui.", "login."},
		"static/shell.js":  {"ui."},
		"static/tour.js":   {"ui."},
	}
	files := make([]string, 0, len(sent))
	for f := range sent {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		b, err := embedded.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		found := keyInScript.FindAllStringSubmatch(string(b), -1)
		if len(found) == 0 && f != "static/shell.js" {
			t.Errorf("%s asks for no texts", f)
		}
		for _, m := range found {
			if strings.HasSuffix(m[1], "_") { // the start of a text that the script completes: checked below
				continue
			}
			has(f, m[1])
			ok := false
			for _, p := range sent[f] {
				ok = ok || strings.HasPrefix(m[1], p)
			}
			if !ok {
				t.Errorf("%s asks for %q, which the server does not send with its page", f, m[1])
			}
		}
	}
	// the texts that login.js builds from a status of the Windows sign-in
	for _, k := range []string{"popup", "timeout", "cancelled", "error", "busy", "no_user", "denied", "mismatch", "expired", "unavailable"} {
		has("login.js", "login.sso_"+k)
	}
	// the texts that search.js builds from the role of a hit
	for _, k := range []string{"sender", "to", "cc", "bcc", "named"} {
		has("search.js", "msg.role_"+k)
	}
	// ui.* texts of the shell scripts
	for _, k := range []string{"ui.network_error", "ui.request_failed", "ui.tour_back", "ui.tour_next", "ui.tour_done", "ui.tour_close", "ui.tour_dialog", "ui.tour_step"} {
		has("shell.js and tour.js", k)
	}
}

func TestTheGuideShowsTheRightStepsToTheRightPerson(t *testing.T) {
	e := newEnv(t, inbox())
	pages := e.pagesOfAllKinds()
	tourKeys := func(html string) map[string]bool {
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`data-tour="([^"]+)" data-tour-title="([^"]+)" data-tour-text="([^"]+)"`).FindAllStringSubmatch(html, -1) {
			if strings.HasPrefix(m[2], "tour.") || strings.HasPrefix(m[3], "tour.") || m[2] == "" || m[3] == "" {
				t.Errorf("the step %s shows the key instead of a text: %q %q", m[1], m[2], m[3])
			}
			out[m[1]] = true
		}
		return out
	}
	for _, lang := range []string{"en", "zh"} {
		owner := tourKeys(pages["search owner/"+lang])
		person := tourKeys(pages["search person/"+lang])
		for _, k := range []string{"tour.theme", "tour.lang", "tour.help", "tour.account", "tour.search", "tour.filters", "tour.results"} {
			if !owner[k] || !person[k] {
				t.Errorf("%s: step %s is missing (owner %v, person %v)", lang, k, owner[k], person[k])
			}
		}
		if !owner["tour.status_owner"] || owner["tour.status_person"] || !person["tour.status_person"] || person["tour.status_owner"] {
			t.Errorf("%s: the step about the index is for the owner, the step about their mail for everybody else: %v %v", lang, owner, person)
		}
		if g := tourKeys(pages["help/"+lang]); !g["tour.help_toc"] || !g["tour.help_body"] || !g["tour.theme"] {
			t.Errorf("%s: the user guide has its steps: %v", lang, g)
		}
		if g := tourKeys(pages["login/"+lang]); len(g) != 0 {
			t.Errorf("%s: the login page has no guide: %v", lang, g)
		}
	}
	if !strings.Contains(pages["search owner/en"], `data-tour-auto="search"`) {
		t.Error("the tour of the search page starts by itself on the first visit")
	}
	if strings.Contains(pages["help/en"], "data-tour-auto") {
		t.Error("the user guide does not start a tour by itself")
	}
}

func TestTheOwnerGetsTheDetailsOfTheIndexAndNobodyElseDoes(t *testing.T) {
	e := newEnv(t, inbox())
	pages := e.pagesOfAllKinds()
	for _, lang := range []string{"en", "zh"} {
		owner, person := pages["search owner/"+lang], pages["search person/"+lang]
		for _, want := range []string{`id="open-status"`, `<dialog id="status-dialog"`, `data-role="owner"`, `id="status-list"`} {
			if !strings.Contains(owner, want) {
				t.Errorf("%s owner: lacks %s", lang, want)
			}
		}
		for _, bad := range []string{`id="open-status"`, `<dialog`, `status-list`, `data-role="owner"`, "open-outlook-owner"} {
			if strings.Contains(person, bad) {
				t.Errorf("%s person: has %s", lang, bad)
			}
		}
		if !strings.Contains(person, `data-role="person"`) || !strings.Contains(person, `id="status-line"`) {
			t.Errorf("%s person: lacks the count of their mail", lang)
		}
		if strings.Contains(person, `ml-notice`) {
			t.Errorf("%s: somebody with an address gets no warning", lang)
		}
	}
	// the text in the viewer for the Outlook button exists for everybody, but its address only comes with the owner's JSON
	if !strings.Contains(pages["search person/en"], `id="open-outlook"`) || !strings.Contains(pages["search person/en"], `id="open-outlook" type="button" class="ml-btn ml-btn-small" hidden`) {
		t.Error("the Outlook button is hidden until the owner is shown a message that can be opened")
	}
	if !strings.Contains(pages["search person/en"], `id="v-colors" type="button" class="ml-btn ml-btn-small" hidden`) {
		t.Error("the button for the colours of the mail is hidden until a mail is shown on a dark page")
	}
}

func TestTheHeaderShowsThePersonAndEscapesTheirName(t *testing.T) {
	e := newEnv(t, inbox())
	e.users.set(eeUna, func(a *accounts.Account) { a.Name = `Una <b>"Person"</b> & Co` })
	sid := e.session(eeUna)
	page := e.pageOf(base+"/", sid)
	if strings.Contains(page, "Una <b>") || !strings.Contains(page, "Una &lt;b&gt;") {
		t.Errorf("a name is text, never markup")
	}
	for _, want := range []string{`data-photo-for="` + eeUna + `"`, `(` + eeUna + `)`, `data-logout`, `<meta name="ml-photo" content="/api/static/hr/{ee_code}.webp">`} {
		if !strings.Contains(page, want) {
			t.Errorf("the header lacks %s", want)
		}
	}
	// the picture is asked for by employee code, from this host
	if strings.Contains(page, "una@example.com") || strings.Contains(page, "Una@Example.com") {
		t.Error("the page does not print the address of the person")
	}
}

func TestThePagesSpeakTheLanguageOfTheVisitor(t *testing.T) {
	e := newEnv(t, inbox())
	pages := e.pagesOfAllKinds()
	for name, html := range pages {
		zh := strings.HasSuffix(name, "/zh")
		if zh != strings.Contains(html, `<html lang="zh"`) || zh == strings.Contains(html, `<html lang="en"`) {
			t.Errorf("%s: the language of the page", name)
		}
		active := `class="ml-lang-link is-active" lang="en"`
		if zh {
			active = `class="ml-lang-link is-active" lang="zh"`
		}
		if !strings.Contains(html, active) {
			t.Errorf("%s: the switch shows the language in use", name)
		}
	}
	if !strings.Contains(pages["login/zh"], "登录") || !strings.Contains(pages["search owner/zh"], "搜索") || !strings.Contains(pages["help/zh"], "使用手册") {
		t.Error("Chinese text")
	}
	if !strings.Contains(pages["login/en"], "Sign in") || !strings.Contains(pages["search owner/en"], "Filters") || !strings.Contains(pages["help/en"], "user guide") {
		t.Error("English text")
	}
	// without a cookie the browser decides
	sid := e.session(eeOwner)
	if h := e.pageOf(base+"/", sid, "Accept-Language", "zh-CN,zh;q=0.9,en;q=0.5"); !strings.Contains(h, `<html lang="zh"`) {
		t.Error("Accept-Language")
	}
	if h := e.pageOf(base+"/", sid, "Accept-Language", "fr-FR,fr;q=0.9"); !strings.Contains(h, `<html lang="en"`) {
		t.Error("another language is English")
	}
	// the switch comes back to the page it was on
	html := e.pageOf(base+"/help", sid)
	if !strings.Contains(html, `href="`+base+`/lang?set=zh&amp;next=%2Fmaillens%2Fhelp"`) {
		t.Errorf("the language link of the user guide")
	}
	// the tab says what the page is, in the language of the visitor
	if !strings.Contains(pages["help/zh"], "<title>使用手册 · MailLens</title>") || !strings.Contains(pages["login/en"], "<title>Sign in · MailLens</title>") {
		t.Error("titles")
	}
}

func TestTheUserGuideIsCompleteInBothLanguages(t *testing.T) {
	e := newEnv(t, inbox())
	pages := e.pagesOfAllKinds()
	en, zh := pages["help/en"], pages["help/zh"]
	section := regexp.MustCompile(`<section id="([a-z]+)"`)
	ids := func(html string) []string {
		var out []string
		for _, m := range section.FindAllStringSubmatch(html, -1) {
			out = append(out, m[1])
		}
		return out
	}
	a, b := ids(en), ids(zh)
	if strings.Join(a, ",") != strings.Join(b, ",") || len(a) < 7 {
		t.Errorf("the same sections in the same order: %v / %v", a, b)
	}
	toc := regexp.MustCompile(`<li><a href="#([a-z]+)">`)
	for name, html := range map[string]string{"en": en, "zh": zh} {
		for _, m := range toc.FindAllStringSubmatch(html, -1) {
			if !strings.Contains(html, `<section id="`+m[1]+`"`) {
				t.Errorf("%s: the contents point to a section that is not there: %s", name, m[1])
			}
		}
		if len(toc.FindAllString(html, -1)) != len(a) {
			t.Errorf("%s: every section is in the contents", name)
		}
	}
	for _, tag := range []string{"<tr>", "<li>", "<h3>", "<kbd>", "<code>", "<table"} {
		if strings.Count(en, tag) != strings.Count(zh, tag) {
			t.Errorf("the guide in the two languages has %d and %d of %s", strings.Count(en, tag), strings.Count(zh, tag), tag)
		}
	}
	// what the guide promises about access is what the program does
	for _, claim := range []string{"Bcc", "distribution list"} {
		if !strings.Contains(en, claim) {
			t.Errorf("the guide does not mention %q", claim)
		}
	}
}

func TestNothingOfAnotherProjectIsLeftInThePages(t *testing.T) {
	leftovers := regexp.MustCompile(`(?i)dash_go|dashgo|timevault|\bdg-|CIM EDGE`)
	err := fs.WalkDir(embedded, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, rerr := embedded.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if m := leftovers.FindString(string(b)); m != "" {
			t.Errorf("%s still says %q", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The attribute hidden is how the scripts hide a button or a note. A class that sets display (a button is inline-flex)
// beats the browser's own rule for it, so the style sheet of the shell has to say it again: found in a browser, where
// the Open in Outlook button showed for people who are not the owner of the mailbox although the script had hidden it.
func TestAnElementWithTheHiddenAttributeStaysHidden(t *testing.T) {
	b, err := embedded.ReadFile("static/shell.css")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^\[hidden\]\s*\{\s*display:\s*none\s*!important;?\s*\}`).Match(b) {
		t.Error("shell.css has no rule that keeps [hidden] elements hidden")
	}
}

// The search and its filters are in a column on the left of the results. The filters end with the button that clears them
// all (for everybody) and the one for unread mail (for the owner of the mailbox only: the read state is the owner's). There
// is no choice of Outlook folder.
func TestTheFiltersAreOnTheLeftAndOnlyTheOwnerHasTheUnreadButton(t *testing.T) {
	e := newEnv(t, inbox())
	pages := e.pagesOfAllKinds()
	for _, lang := range []string{"en", "zh"} {
		owner, person := pages["search owner/"+lang], pages["search person/"+lang]
		for who, html := range map[string]string{"owner": owner, "person": person} {
			side, answer := strings.Index(html, `class="ml-side"`), strings.Index(html, `class="ml-answer"`)
			form, results := strings.Index(html, `id="search-form"`), strings.Index(html, `id="results"`)
			if side < 0 || answer < side || form < side || form > answer || results < answer {
				t.Errorf("%s %s: the search and the filters come before the results, in a column of their own", lang, who)
			}
			for _, want := range []string{`id="q"`, `id="from"`, `id="since"`, `id="until"`, `id="sort"`, `id="attach"`, `id="clear"`} {
				if i := strings.Index(html, want); i < side || i > answer {
					t.Errorf("%s %s: %s is not in the column on the left", lang, who, want)
				}
			}
			for _, bad := range []string{`id="folder"`, "<select id=\"folder\"", "All folders", "所有文件夹", "<details"} {
				if strings.Contains(html, bad) {
					t.Errorf("%s %s: the page still has %s", lang, who, bad)
				}
			}
			if strings.Contains(html, `class="ml-viewer"`) && strings.Index(html, `class="ml-viewer"`) < answer {
				t.Errorf("%s %s: the viewer comes after the results", lang, who)
			}
		}
		if !strings.Contains(owner, `id="unread"`) || !strings.Contains(owner, `ml-toggle" aria-pressed="false"`) {
			t.Errorf("%s: the owner has the button for unread mail", lang)
		}
		if strings.Contains(person, `id="unread"`) || strings.Contains(person, "ml-toggle") {
			t.Errorf("%s: somebody else has no button for unread mail", lang)
		}
	}
}

// The viewer is below the header and above the footer, so it never covers the bar at the top.
func TestTheViewerStaysBelowTheHeaderAndAboveTheFooter(t *testing.T) {
	css, err := embedded.ReadFile("static/search.css")
	if err != nil {
		t.Fatal(err)
	}
	rule := regexp.MustCompile(`(?s)\.ml-viewer\s*\{([^}]*)\}`).FindStringSubmatch(string(css))
	if rule == nil {
		t.Fatal("no rule for the viewer")
	}
	for _, want := range []string{"position: fixed", "top: var(--ml-header-h", "bottom: var(--ml-footer-h"} {
		if !strings.Contains(rule[1], want) {
			t.Errorf("the viewer lacks %q: %s", want, rule[1])
		}
	}
	z := regexp.MustCompile(`z-index:\s*(\d+)`).FindStringSubmatch(rule[1])
	shell, _ := embedded.ReadFile("static/shell.css")
	header := regexp.MustCompile(`\.ml-header\s*\{[^}]*z-index:\s*(\d+)`).FindStringSubmatch(string(shell))
	if z == nil || header == nil || len(z[1]) > len(header[1]) || (len(z[1]) == len(header[1]) && z[1] >= header[1]) {
		t.Errorf("the viewer is under the header: %v / %v", z, header)
	}
}
