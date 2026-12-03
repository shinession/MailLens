// Package mailhtml turns the HTML of a mail, as Outlook gives it, into a document that can be shown on a page of its own
// without trusting the mail: the pictures that the mail carries (cid: references) are put into the text, everything that
// can run or load something is taken out, and every address that leaves the page is a plain link.
//
// What this does is hygiene, not the wall around the mail. The wall is the way the document is served and framed (internal/web:
// a Content-Security-Policy that allows no script, no network and nothing but pictures that are in the document, and an
// iframe with the sandbox attribute), which a browser enforces whatever this package leaves in. The document of a mail is
// the one place where text that somebody else wrote is shown as markup, so both exist, and the tests of both are run.
//
// The pictures are put into the document as data: addresses on purpose. The document is shown in a sandboxed frame, whose
// origin is unique, so a request of the frame for a picture of this site carries no cookie and would be refused. The
// document is therefore complete in itself.
package mailhtml

import (
	"encoding/base64"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// Image is a picture that a mail shows inside its text. Its type is found in its content (DetectImage), not in a name.
type Image struct {
	Data []byte
}

// DetectImage says whether data is a picture that a mail may show, and of what type. Only formats that a browser draws as
// a picture and that cannot carry script are accepted (not SVG), and the type comes from the content, never from a name.
func DetectImage(data []byte) (mime string, ok bool) {
	if len(data) == 0 {
		return "", false
	}
	switch m := http.DetectContentType(data); m {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return m, true
	}
	return "", false
}

// cidRe finds the references to pictures of the mail: cid:image001.png@01D9F7E2.5C8E7F10 in a src or background
// attribute, or in a url() of a style.
var cidRe = regexp.MustCompile(`(?i)\bcid:([^"'\s<>)]+)`)

// CIDKey is the form in which a reference to a picture of the mail is compared: the text after "cid:" without character
// references, percent escapes and angle brackets, in lower case. The content id of an attachment is written the same way.
func CIDKey(ref string) string {
	ref = html.UnescapeString(ref)
	if u, err := url.PathUnescape(ref); err == nil {
		ref = u
	}
	return strings.ToLower(strings.Trim(strings.TrimSpace(ref), "<>\"' \t\r\n"))
}

// CIDRefs lists the pictures that the HTML refers to, as CIDKey writes them, each once, in the order of their first use.
// It finds a reference wherever the text holds one, which is a few more than the ones that are shown (one in a comment, for
// instance): to save a picture that is not shown costs a file, and to miss one costs a picture.
func CIDRefs(src string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range cidRe.FindAllStringSubmatch(src, -1) {
		k := CIDKey(m[1])
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	return out
}

// Options say where the pictures of the mail are.
type Options struct {
	// Image returns the picture for a reference in the form of CIDKey. ok is false when there is none (it was never saved,
	// or it is not a picture of a kind that may be shown).
	Image func(key string) (Image, bool)
	// Dark writes the document for the dark theme of the page: the colours that the mail sets are changed to fit a dark page
	// (see dark.go) and the page behind the mail is dark. Without it the mail is on a white page, as its author saw it.
	Dark bool
	// Notice, when it is set, is asked for a line of text once the document is written, with what became of the pictures. A
	// text that it returns is shown above the mail, in a box of its own, as text: it can say that pictures from other sites
	// were not loaded. An empty text shows nothing.
	Notice func(Result) string
}

// Result is the document and what happened to the pictures of the mail.
type Result struct {
	Document string
	Pictures int // references to pictures of the mail that were filled in
	Missing  int // references to pictures that the mail refers to and that are not there
	Remote   int // pictures that the mail takes from another site and that are not loaded
}

type urlKind int

const (
	urlRelative urlKind = iota
	urlFragment
	urlHTTP
	urlMailto
	urlTel
	urlCID
	urlData
	urlOther
)

var schemeRe = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.\-]*):`)

var dataImageRe = regexp.MustCompile(`(?i)^data:image/(png|jpeg|jpg|gif|webp|bmp)(;[a-z0-9=\-]+)*;base64,[a-z0-9+/=\s]*$`)

// classifyURL says what an address in an attribute is, after what a browser does to it before it looks: character
// references are read, tabs and line breaks inside it are dropped and the control characters and spaces around it are
// trimmed, so that "java&#09;script:" is a javascript: address. The cleaned address is returned too.
func classifyURL(raw string) (urlKind, string) {
	u := html.UnescapeString(raw)
	u = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, u)
	u = strings.TrimFunc(u, func(r rune) bool { return r <= ' ' })
	switch {
	case u == "":
		return urlRelative, u
	case strings.HasPrefix(u, "#"):
		return urlFragment, u
	case strings.HasPrefix(u, "//"):
		return urlHTTP, u
	}
	m := schemeRe.FindStringSubmatch(u)
	if m == nil {
		return urlRelative, u
	}
	switch strings.ToLower(m[1]) {
	case "http", "https":
		return urlHTTP, u
	case "mailto":
		return urlMailto, u
	case "tel":
		return urlTel, u
	case "cid":
		return urlCID, u
	case "data":
		if dataImageRe.MatchString(u) {
			return urlData, u
		}
	}
	return urlOther, u
}

// tagsDropped are the elements that are left out (the tags only: what stands between them is shown as text or tags of its
// own, and the lexer has already read it that way). Nothing here is something a mail needs to look like it did.
var tagsDropped = map[string]bool{
	"script": true, "iframe": true, "frame": true, "frameset": true, "object": true, "embed": true, "applet": true,
	"base": true, "link": true, "meta": true, "plaintext": true, "xmp": true, "noembed": true, "noframes": true,
	"svg": true, "math": true, "template": true, "portal": true, "audio": true, "video": true, "source": true,
	"track": true, "canvas": true, "form": true, "input": true, "button": true, "select": true, "textarea": true,
	"optgroup": true, "option": true, "datalist": true, "dialog": true,
}

// attrsDropped are attributes that are never copied.
var attrsDropped = map[string]bool{
	"srcdoc": true, "action": true, "formaction": true, "ping": true, "codebase": true, "data": true, "classid": true,
	"code": true, "archive": true, "manifest": true, "profile": true, "longdesc": true, "contenteditable": true,
	"autofocus": true, "target": true, "rel": true, "download": true, "is": true, "xlink:href": true,
}

// attrsPicture are attributes whose value is the address of a picture.
var attrsPicture = map[string]bool{"src": true, "background": true, "poster": true, "lowsrc": true, "dynsrc": true}

var (
	nameRe     = regexp.MustCompile(`^[a-z][a-z0-9:_.\-]*$`)
	attrNameRe = regexp.MustCompile(`^[a-z0-9:_.\-]+$`)

	// url( ... ): a url that the text ends in is a url for a browser as well, so the closing parenthesis may be the end
	cssURLRe    = regexp.MustCompile(`(?i)url\(\s*("[^"]*"?|'[^']*'?|[^)]*?)\s*(?:\)|$)`)
	cssImportRe = regexp.MustCompile(`(?i)@import\b[^;{}]*;?`)
	cssBadRe    = regexp.MustCompile(`(?i)expression\s*\(|behaviou?r\s*:|-moz-binding\s*:|(?:java|vb)script\s*:|(?:-webkit-)?image-set\s*\(`)
)

// pageCSS is what the document says before the mail does, whatever the colours: the margins and the font of a mail program, and
// pictures that do not outgrow the frame.
const pageCSS = `body{margin:0;padding:12px 16px;font:14px/1.45 Calibri,"Segoe UI","Microsoft YaHei UI","Microsoft YaHei",Arial,sans-serif;overflow-wrap:anywhere}img{max-width:100%;height:auto}`

// baseCSS adds a white page like the one of a mail program, so that the mail looks as its author saw it in the dark theme of
// this site too.
const baseCSS = `html{background:#fff;color:#000}` + pageCSS + `a{color:#0563c1}`

const prologue = `<meta charset="utf-8"><meta name="color-scheme" content="light"><style>` + baseCSS + `</style>`

// darkPrologue is the same for the dark theme: the page is what white becomes in a dark mail, the text what black becomes.
var darkPrologue = `<meta charset="utf-8"><meta name="color-scheme" content="dark"><style>html{background:` + darkPage + `;color:` + darkInk +
	`;color-scheme:dark}` + pageCSS + `a{color:` + darkLink + `}</style>`

// cssLT is how a "<" is written in a style sheet: as the escape of the character, which means the same to a browser and
// is not markup.
const cssLT = `\3c `

type renderer struct {
	opt      Options
	dk       *darker // changes the colours of the mail for a dark page, nil for the white one
	out      strings.Builder
	res      Result
	images   map[string]string // the data address of a picture by its key, "" for a key that has none
	injected bool
	noteAt   int  // where the notice goes: the place in the output after the start of the body, or -1 when there is none yet
	bodySeen bool // the mail has a body tag, and noteAt is behind it
}

// Render writes the HTML of a mail as a document for the sandboxed frame.
func Render(src string, opt Options) Result {
	r := &renderer{opt: opt, images: map[string]string{}, noteAt: -1}
	if opt.Dark {
		r.dk = &darker{}
	}
	r.out.Grow(len(src) + 1024)
	r.out.WriteString("<!doctype html>")
	l := &lexer{s: src}
	for {
		tok, ok := l.next()
		if !ok {
			break
		}
		switch tok.kind {
		case tokComment:
			// nothing a browser shows, and where the conditional comments of Word live
		case tokText:
			if !r.injected && strings.TrimSpace(tok.raw) == "" {
				continue
			}
			r.ensureHead()
			// A '<' that is not the start of a tag is escaped. What is left out around it (a comment, a tag that is not
			// wanted) could otherwise bring it together with the text after it into a tag that nobody has checked:
			// "<" + (a comment) + "script>" is <script>.
			r.out.WriteString(strings.ReplaceAll(tok.raw, "<", "&lt;"))
		case tokRaw:
			if tok.name == "style" {
				// the same for a style sheet: what is taken out of it must not leave "</style" behind
				r.out.WriteString(strings.ReplaceAll(r.cleanCSS(tok.raw), "<", cssLT))
			}
			// the text of a script is dropped with its tags
		case tokEnd:
			if !nameRe.MatchString(tok.name) || tagsDropped[tok.name] {
				continue
			}
			r.out.WriteString("</" + tok.name + ">")
			if tok.name == "head" && r.noteAt < 0 {
				r.noteAt = r.out.Len() // a mail with a head and no body tag: the notice goes where its body starts
			}
		case tokStart:
			if !nameRe.MatchString(tok.name) || tagsDropped[tok.name] {
				continue
			}
			r.start(tok)
		}
	}
	r.ensureHead()
	doc := r.out.String()
	if opt.Notice != nil && r.noteAt >= 0 {
		if text := strings.TrimSpace(opt.Notice(r.res)); text != "" {
			open := noticeOpen
			if r.dk != nil {
				open = noticeOpenDark
			}
			doc = doc[:r.noteAt] + open + html.EscapeString(text) + "</div>" + doc[r.noteAt:]
		}
	}
	r.res.Document = doc
	return r.res
}

// noticeOpen starts the box of the notice. Its style is in the element and not in the style sheet of the document, where a
// style sheet of the mail could meet it.
const noticeOpen = `<div style="margin:0 0 12px;padding:6px 10px;border:1px solid #e0c36a;background:#fff8e1;color:#5c4a00;font:13px/1.4 'Segoe UI','Microsoft YaHei UI',Arial,sans-serif">`

// noticeOpenDark is the box of the notice on a dark page.
const noticeOpenDark = `<div style="margin:0 0 12px;padding:6px 10px;border:1px solid #6b5a22;background:#2d2810;color:#e6d9a2;font:13px/1.4 'Segoe UI','Microsoft YaHei UI',Arial,sans-serif">`

// head is what the document says before the mail does.
func (r *renderer) head() string {
	if r.dk != nil {
		return darkPrologue
	}
	return prologue
}

// ensureHead writes the head of the document, with what comes before the mail, when the mail has not opened one.
func (r *renderer) ensureHead() {
	if r.injected {
		return
	}
	r.injected = true
	r.out.WriteString("<head>" + r.head() + "</head>")
	r.noteAt = r.out.Len() // a mail without a head is all body: the notice goes first
}

// start writes a start tag with the attributes that are kept.
func (r *renderer) start(tok token) {
	switch tok.name {
	case "html":
	case "head":
		if !r.injected {
			r.injected = true
			r.out.WriteString("<head>" + r.head())
			return
		}
	default:
		r.ensureHead()
	}
	var b strings.Builder
	b.WriteString("<" + tok.name)
	seen := map[string]bool{}
	linkOK := false
	for _, a := range tok.attrs {
		if !attrNameRe.MatchString(a.name) || strings.HasPrefix(a.name, "on") || attrsDropped[a.name] || seen[a.name] {
			continue
		}
		seen[a.name] = true
		val, keep := a.val, true
		switch {
		case a.name == "style":
			val = html.EscapeString(r.cleanCSS(html.UnescapeString(a.val)))
		case a.name == "srcset":
			r.res.Remote++
			keep = false
		case a.name == "href":
			kind, u := classifyURL(a.val)
			switch kind {
			case urlHTTP:
				linkOK = true
				val = html.EscapeString(u)
			case urlMailto, urlTel, urlFragment:
				val = html.EscapeString(u)
			default:
				keep = false // relative (there is no place for it to be relative to), javascript:, file:, data:, cid:...
			}
		case attrsPicture[a.name]:
			val, keep = r.picture(a.val)
		default:
			if r.dk != nil {
				val = r.dk.attribute(tok.name, a.name, val) // bgcolor, the colour of a font, the colours of a body
			}
			val = strings.ReplaceAll(val, `"`, "&quot;")
		}
		if !keep {
			continue
		}
		if a.hasVal || a.name == "href" || attrsPicture[a.name] || a.name == "style" {
			b.WriteString(" " + a.name + `="` + val + `"`)
		} else {
			b.WriteString(" " + a.name)
		}
	}
	if linkOK && (tok.name == "a" || tok.name == "area") {
		b.WriteString(` target="_blank" rel="noopener noreferrer"`)
	}
	b.WriteString(">")
	r.out.WriteString(b.String())
	if tok.name == "body" && !r.bodySeen {
		r.bodySeen, r.noteAt = true, r.out.Len() // the first body tag counts, and a mail without one gets the notice after its head
	}
}

// picture decides what an address of a picture becomes: a picture of the mail is put in as a data: address, a picture that
// is a data: address already stays if it is of a kind that may be shown, and everything else (another site, a file, a
// script) is dropped. keep is false when the attribute goes.
func (r *renderer) picture(raw string) (val string, keep bool) {
	kind, u := classifyURL(raw)
	switch kind {
	case urlCID:
		if d := r.cid(u[len("cid:"):]); d != "" {
			return d, true
		}
		return "", false
	case urlData:
		return html.EscapeString(u), true
	case urlHTTP:
		r.res.Remote++
	}
	return "", false
}

// cid returns the data: address of a picture of the mail, or "" when there is none. Each reference is looked up once.
func (r *renderer) cid(ref string) string {
	key := CIDKey(ref)
	if d, known := r.images[key]; known {
		if d == "" {
			r.res.Missing++
		} else {
			r.res.Pictures++
		}
		return d
	}
	d := ""
	if r.opt.Image != nil {
		if img, ok := r.opt.Image(key); ok {
			if mime, ok := DetectImage(img.Data); ok {
				d = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img.Data)
			}
		}
	}
	r.images[key] = d
	if d == "" {
		r.res.Missing++
	} else {
		r.res.Pictures++
	}
	return d
}

// cleanCSS fills in the pictures of the mail in a style sheet or a style attribute, drops what loads other styles and
// leaves every other address out. This is hygiene like the rest: the policy of the document stops a stylesheet or a
// picture of another site whatever the text says.
func (r *renderer) cleanCSS(css string) string {
	css = cssImportRe.ReplaceAllString(css, "")
	css = cssBadRe.ReplaceAllString(css, "x-blocked:")
	css = cssURLRe.ReplaceAllStringFunc(css, func(m string) string {
		inner := cssURLRe.FindStringSubmatch(m)[1]
		inner = strings.Trim(inner, `"'`)
		switch kind, u := classifyURL(inner); kind {
		case urlCID:
			if d := r.cid(u[len("cid:"):]); d != "" {
				return `url("` + d + `")`
			}
		case urlData:
			return `url("` + u + `")`
		case urlHTTP:
			r.res.Remote++
		}
		return "none"
	})
	if r.dk != nil {
		css = r.dk.css(css) // the pictures are in by now: what is inside url() is not read as a colour
	}
	return css
}
