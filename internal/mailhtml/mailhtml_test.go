package mailhtml

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"strings"
	"testing"
)

// a real 1 x 1 PNG, and a few bytes that are not a picture
var (
	png1x1 = mustB64("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg==")
	gif1x1 = []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
)

func mustB64(s string) []byte {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

func images(m map[string][]byte) Options {
	return Options{Image: func(key string) (Image, bool) {
		b, ok := m[key]
		return Image{Data: b}, ok
	}}
}

func lex(s string) []token {
	l := &lexer{s: s}
	var out []token
	for {
		t, ok := l.next()
		if !ok {
			return out
		}
		out = append(out, t)
	}
}

func TestLexerReadsTagsTheWayBrowsersDo(t *testing.T) {
	type want struct {
		kind  tokenKind
		name  string
		attrs string // name=value;name=value
	}
	attrs := func(t token) string {
		var p []string
		for _, a := range t.attrs {
			p = append(p, a.name+"="+a.val)
		}
		return strings.Join(p, ";")
	}
	cases := []struct {
		name string
		in   string
		want []want
	}{
		{"plain", `<p class=MsoNormal>Hi</p>`, []want{{tokStart, "p", "class=MsoNormal"}, {tokText, "", ""}, {tokEnd, "p", ""}}},
		{"quotes", `<a href="x y" title='a"b'>`, []want{{tokStart, "a", `href=x y;title=a"b`}}},
		{"slashes separate attributes", `<img/src=x/onerror=y>`, []want{{tokStart, "img", "src=x/onerror=y"}}},
		{"upper case", `<IMG SRC="A.PNG">`, []want{{tokStart, "img", "src=A.PNG"}}},
		{"a quote that is not closed drops the tag", `<a href="x>text</a>`, []want{{tokComment, "", ""}}},
		{"a less-than sign in text", `a < b <3 c`, []want{{tokText, "", ""}}},
		{"comment", `x<!-- <b> -->y`, []want{{tokText, "", ""}, {tokComment, "", ""}, {tokText, "", ""}}},
		{"comment closed by --!>", `<!-- a --!>b`, []want{{tokComment, "", ""}, {tokText, "", ""}}},
		{"the empty comments", `<!--><!--->z`, []want{{tokComment, "", ""}, {tokComment, "", ""}, {tokText, "", ""}}},
		{"a comment that is not closed", `<!-- a <b>`, []want{{tokComment, "", ""}}},
		{"downlevel revealed", `<![if !vml]><img src=a><![endif]>`, []want{{tokComment, "", ""}, {tokStart, "img", "src=a"}, {tokComment, "", ""}}},
		{"doctype and xml", `<!DOCTYPE html><?xml version="1.0"?>`, []want{{tokComment, "", ""}, {tokComment, "", ""}}},
		{"script text is not markup", `<script>if (a<b) {x="</p>"}</script>z`, []want{{tokStart, "script", ""}, {tokRaw, "script", ""}, {tokEnd, "script", ""}, {tokText, "", ""}}},
		{"an end tag that only starts like script", `<script>a</scripts>b</SCRIPT >c`, []want{{tokStart, "script", ""}, {tokRaw, "script", ""}, {tokEnd, "script", ""}, {tokText, "", ""}}},
		{"style text", `<style>p>a{}</style>`, []want{{tokStart, "style", ""}, {tokRaw, "style", ""}, {tokEnd, "style", ""}}},
		{"a script that is not closed takes the rest", `<script>alert(1)`, []want{{tokStart, "script", ""}, {tokRaw, "script", ""}}},
		{"an empty script", `<script></script>`, []want{{tokStart, "script", ""}, {tokEnd, "script", ""}}},
	}
	for _, c := range cases {
		got := lex(c.in)
		if len(got) != len(c.want) {
			t.Errorf("%s: %d tokens %+v, want %d", c.name, len(got), got, len(c.want))
			continue
		}
		for i, w := range c.want {
			g := got[i]
			if g.kind != w.kind || g.name != w.name || (w.attrs != "" && attrs(g) != w.attrs) {
				t.Errorf("%s: token %d is %v %q %q, want %v %q %q", c.name, i, g.kind, g.name, attrs(g), w.kind, w.name, w.attrs)
			}
		}
	}
}

func TestLexerNeverLosesOrInventsText(t *testing.T) {
	// every byte of the source is in exactly one token, in order
	for _, in := range []string{
		"", "plain", "<", "<<", "a<b", "<p", "<p a", `<p a="`, `<p a='x`, "<!--", "<!", "<?", "</", "</p", "</p ", "<p/>",
		`<a href=x>t</a><!-- c --><style>x</style><script>y</script>z`, "<a\x00b>", "\xff\xfe<p>\x00",
	} {
		var b strings.Builder
		for _, tok := range lex(in) {
			b.WriteString(tok.raw)
		}
		if b.String() != in {
			t.Errorf("%q: the tokens say %q", in, b.String())
		}
	}
}

func TestCIDKeyAndRefs(t *testing.T) {
	for in, want := range map[string]string{
		"image001.png@01D9F7E2.5C8E7F10": "image001.png@01d9f7e2.5c8e7f10",
		"<Image001.PNG@01D9>":            "image001.png@01d9",
		"image001.png%4001D9":            "image001.png@01d9",
		"image001.png&#64;01D9":          "image001.png@01d9",
		"  x  ":                          "x",
	} {
		if got := CIDKey(in); got != want {
			t.Errorf("CIDKey(%q) = %q, want %q", in, got, want)
		}
	}
	src := `<img src="cid:A@1"><td background=cid:B@2><div style="background:url(cid:A@1)"><p>decid:no and CID:c@3</p><!-- cid:d@4 -->`
	got := strings.Join(CIDRefs(src), ",")
	if got != "a@1,b@2,c@3,d@4" {
		t.Errorf("refs: %s", got)
	}
}

func TestDetectImageGoesByContentAndRefusesSVG(t *testing.T) {
	if m, ok := DetectImage(png1x1); !ok || m != "image/png" {
		t.Errorf("png: %q %v", m, ok)
	}
	if m, ok := DetectImage(gif1x1); !ok || m != "image/gif" {
		t.Errorf("gif: %q %v", m, ok)
	}
	for name, b := range map[string][]byte{
		"svg":  []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`),
		"html": []byte(`<html><script>alert(1)</script>`),
		"text": []byte("hello"),
		"exe":  []byte("MZ\x90\x00"),
		"none": nil,
	} {
		if _, ok := DetectImage(b); ok {
			t.Errorf("%s must not be taken for a picture", name)
		}
	}
}

func TestPicturesOfTheMailAreFilledIn(t *testing.T) {
	src := `<html><head><meta http-equiv="Content-Type" content="text/html; charset=gb2312"><style>p.MsoNormal{margin:0}</style></head>` +
		`<body lang=EN-US><p class=MsoNormal><img width=10 height=10 src="cid:Logo.PNG@01D9" alt="logo"> <img src=cid:logo.png@01d9> <img src="cid:gone@1" alt="gone"></p></body></html>`
	res := Render(src, images(map[string][]byte{"logo.png@01d9": png1x1}))
	doc := res.Document
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png1x1)
	if strings.Count(doc, `src="`+data+`"`) != 2 {
		t.Errorf("both references to the logo are filled in, whatever their case or quotes:\n%s", doc)
	}
	if strings.Contains(doc, "cid:") {
		t.Errorf("no reference to a picture is left in the document:\n%s", doc)
	}
	if !strings.Contains(doc, `alt="gone"`) || res.Pictures != 2 || res.Missing != 1 || res.Remote != 0 {
		t.Errorf("a picture that is not there keeps its text: %+v\n%s", res, doc)
	}
	for _, want := range []string{"<!doctype html>", `<meta charset="utf-8">`, "background:#fff", "<style>p.MsoNormal{margin:0}</style>", `<body lang="EN-US">`} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document lacks %q:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "gb2312") {
		t.Errorf("the character set of the document is ours: it is UTF-8")
	}
	if strings.Index(doc, "background:#fff") > strings.Index(doc, "p.MsoNormal") {
		t.Errorf("the mail's own styles come after ours, so that they win")
	}
}

func TestAPictureThatIsNotAPictureIsNotShown(t *testing.T) {
	src := `<img src="cid:a@1"><img src="cid:b@1">`
	res := Render(src, images(map[string][]byte{"a@1": []byte(`<svg onload=alert(1)>`), "b@1": png1x1}))
	if strings.Count(res.Document, "data:image/png") != 1 || strings.Contains(res.Document, "svg") || res.Missing != 1 {
		t.Errorf("only what is a picture by its content is shown: %+v\n%s", res, res.Document)
	}
}

func TestPicturesInStylesAndBackgrounds(t *testing.T) {
	src := `<table background="cid:bg@1"><tr><td style="background:url(&quot;cid:bg@1&quot;) no-repeat; color:red">x</td></tr></table>` +
		`<style>.a{background:url(cid:bg@1)}.b{background:url(http://evil.example/x.png)}.c{background:url('//evil.example/x')}@import url(http://evil.example/x.css);.d{color:blue}</style>`
	res := Render(src, images(map[string][]byte{"bg@1": gif1x1}))
	doc := res.Document
	if strings.Contains(doc, "evil.example") || strings.Contains(doc, "@import") || strings.Contains(doc, "cid:") {
		t.Errorf("nothing of another site and no import:\n%s", doc)
	}
	if strings.Count(doc, "data:image/gif") != 3 || !strings.Contains(doc, "color:red") || !strings.Contains(doc, ".d{color:blue}") || res.Remote != 2 {
		t.Errorf("the pictures of the mail and the rest of the styles stay: %+v\n%s", res, doc)
	}
}

func TestWhatCanRunIsTakenOut(t *testing.T) {
	for name, in := range map[string]string{
		"script":              `<p>a</p><script>alert(1)</script><p>b</p>`,
		"script with src":     `<SCRIPT SRC=//evil.example/x.js></SCRIPT>`,
		"script not closed":   `<script>alert(1)`,
		"split tag":           `<scr<script>ipt>alert(1)</scr</script>ipt>`,
		"event attribute":     `<img src=x onerror=alert(1)>`,
		"event with slashes":  `<img/src=x/onerror=alert(1)>`,
		"event after quote":   `<img src="x" "onerror=alert(1)">`,
		"upper case event":    `<body ONLOAD=alert(1)>`,
		"javascript link":     `<a href="javascript:alert(1)">x</a>`,
		"javascript entities": `<a href="jav&#x09;ascript:alert(1)">x</a>`,
		"javascript spaces":   "<a href=\" \x01javascript:alert(1)\">x</a>",
		"vbscript":            `<a href="vbscript:msgbox(1)">x</a>`,
		"data link":           `<a href="data:text/html,<script>alert(1)</script>">x</a>`,
		"svg":                 `<svg onload=alert(1)><script>alert(1)</script></svg>`,
		"math":                `<math><mi xlink:href="javascript:alert(1)">x</mi></math>`,
		"iframe":              `<iframe src="http://evil.example/"></iframe><iframe srcdoc="<script>alert(1)</script>"></iframe>`,
		"object and embed":    `<object data="x.swf"></object><embed src="x.swf"><applet code=x></applet>`,
		"form":                `<form action="http://evil.example/"><input name=a><button formaction="http://evil.example/">x</button></form>`,
		"base":                `<base href="http://evil.example/">`,
		"link":                `<link rel=stylesheet href="http://evil.example/x.css">`,
		"meta refresh":        `<meta http-equiv="refresh" content="0;url=http://evil.example/">`,
		"style expression":    `<div style="width:expression(alert(1))">x</div>`,
		"style behavior":      `<div style="behavior:url(x.htc)">x</div>`,
		"style import":        `<style>@import "http://evil.example/x.css";</style>`,
		"plaintext":           `<plaintext><script>alert(1)</script>`,
		"xmp":                 `<xmp><script>alert(1)</script></xmp>`,
		"textarea":            `<textarea></textarea><img src=x onerror=alert(1)>`,
		"video":               `<video src="http://evil.example/x.mp4" onerror=alert(1)></video>`,
		"ping":                `<a href="http://example.com/" ping="http://evil.example/">x</a>`,
		"joined by a comment": `<<!00>sCript>alert(1)<<!--x-->/script>`,
		"joined by a tag":     `<<iframe>script>alert(1)</script>`,
		"joined in a style":   `<style></st@import a;yle><img src=x onerror=alert(1)></style>`,
		"joined in an attr":   `<div style="}</st@import a;yle><img src=x onerror=1>">x</div>`,
	} {
		for _, dark := range []bool{false, true} {
			doc := Render(in, Options{Dark: dark}).Document
			if problems := problemsIn(doc); len(problems) > 0 {
				t.Errorf("%s (dark %v): %s\ninput:  %s\noutput: %s", name, dark, strings.Join(problems, "; "), in, doc)
			}
		}
	}
}

func TestLinksOpenInANewTabAndOnlyWhereTheyShouldGo(t *testing.T) {
	doc := Render(`<a href="https://example.com/a?x=1&y=2" target=_self rel=x>web</a> <a href="mailto:a@example.com">mail</a> <a href="#top">up</a> <a href="www.example.com">bare</a> <a>none</a>`, Options{}).Document
	for _, want := range []string{
		`<a href="https://example.com/a?x=1&amp;y=2" target="_blank" rel="noopener noreferrer">web</a>`,
		`<a href="mailto:a@example.com">mail</a>`, `<a href="#top">up</a>`, `<a>bare</a>`, `<a>none</a>`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document lacks %q:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "_self") || strings.Contains(doc, "rel=x") {
		t.Errorf("the target and the rel of the mail do not count:\n%s", doc)
	}
}

func TestPicturesOfOtherSitesAreNotLoadedAndAreCounted(t *testing.T) {
	res := Render(`<img src="http://track.example/p.gif"><img src="//cdn.example/l.png"><img srcset="a.png 1x, http://x.example/b.png 2x" src="b.png"><td background="https://cdn.example/bg.png">x</td>`, Options{})
	if strings.Contains(res.Document, "example") || strings.Contains(res.Document, "src=") && !strings.Contains(res.Document, "<img>") {
		t.Errorf("no address of another site is left:\n%s", res.Document)
	}
	if res.Remote != 4 {
		t.Errorf("remote pictures counted: %d\n%s", res.Remote, res.Document)
	}
}

func TestDataPicturesStayOnlyWhenTheyArePictures(t *testing.T) {
	good := "data:image/png;base64," + base64.StdEncoding.EncodeToString(png1x1)
	doc := Render(`<img src="`+good+`"><img src="data:image/svg+xml;base64,PHN2Zz4="><img src="data:text/html;base64,PHNjcmlwdD4=">`, Options{}).Document
	if strings.Count(doc, "data:") != 1 || !strings.Contains(doc, good) {
		t.Errorf("only the png stays:\n%s", doc)
	}
}

func TestTheStructureOfWordMailSurvives(t *testing.T) {
	src := `<html xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office"><head>` +
		`<!--[if gte mso 9]><xml><o:OfficeDocumentSettings><o:AllowPNG/></o:OfficeDocumentSettings></xml><![endif]-->` +
		`<style><!-- p.MsoNormal {margin:0cm; font-size:11.0pt} --></style></head>` +
		`<body lang=ZH-CN><div class=WordSection1><p class=MsoNormal><o:p>&nbsp;</o:p></p>` +
		`<![if !vml]><img width=120 height=40 src="cid:image001.png@01D9" v:shapes="Picture_x0020_1"><![endif]>` +
		`<table class=MsoTableGrid border=1 cellspacing=0 cellpadding=0><tr><td width=100 nowrap valign=top style='border:solid windowtext 1.0pt'>你好 &amp; hi</td></tr></table></div></body></html>`
	doc := Render(src, images(map[string][]byte{"image001.png@01d9": png1x1})).Document
	for _, want := range []string{
		`<html xmlns:v="urn:schemas-microsoft-com:vml" xmlns:o="urn:schemas-microsoft-com:office:office">`,
		"p.MsoNormal {margin:0cm; font-size:11.0pt}", `<body lang="ZH-CN">`, `<div class="WordSection1">`, `<o:p>&nbsp;</o:p>`,
		`<img width="120" height="40" src="data:image/png;base64,`, `v:shapes="Picture_x0020_1">`,
		`<table class="MsoTableGrid" border="1" cellspacing="0" cellpadding="0">`,
		`<td width="100" nowrap valign="top" style="border:solid windowtext 1.0pt">你好 &amp; hi</td>`,
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("the document lacks %q:\n%s", want, doc)
		}
	}
	if strings.Contains(doc, "OfficeDocumentSettings") || strings.Contains(doc, "[if") {
		t.Errorf("the comments of Word are gone:\n%s", doc)
	}
}

func TestAnEmptyOrTextOnlyMailStillGetsAHead(t *testing.T) {
	for _, in := range []string{"", "   ", "just text", "<p>x</p>"} {
		doc := Render(in, Options{}).Document
		if !strings.HasPrefix(doc, "<!doctype html><head><meta charset=\"utf-8\">") && !strings.HasPrefix(doc, "<!doctype html>") {
			t.Errorf("%q: %s", in, doc)
		}
		if !strings.Contains(doc, `<meta charset="utf-8">`) {
			t.Errorf("%q: no character set: %s", in, doc)
		}
	}
}

func TestWhatIsTakenOutOfAStyleCannotLeaveItsEndBehind(t *testing.T) {
	// "@import a;" is cut out of the style sheet, which joins "</st" and "yle>" into the end of the element
	for _, in := range []string{
		`<style></st@import a;yle><img src=x onerror=alert(1)></style>`,
		`<style></st/*c*/yle><img src=x onerror=alert(1)></style>`,
		`<style></st@import "x";yle><script>alert(1)</script></style>`,
	} {
		doc := Render(in, Options{}).Document
		for _, tok := range lex(doc) {
			if tok.kind == tokStart && (tok.name == "img" || tok.name == "script") {
				t.Errorf("%q: a %s element came out:\n%s", in, tok.name, doc)
			}
		}
		if p := problemsIn(doc); len(p) > 0 {
			t.Errorf("%q: %v", in, p)
		}
	}
}

func TestANoticeGoesAboveTheMailAsText(t *testing.T) {
	var got Result
	opt := Options{Notice: func(r Result) string { got = r; return " Pictures <b>from other sites</b> were not loaded. " }}
	res := Render(`<html><head><title>t</title></head><body class=x><p>hi<img src="http://example.com/a.png"></p></body></html>`, opt)
	if got.Remote != 1 || got.Pictures != 0 || got.Missing != 0 {
		t.Errorf("the notice is asked for with what became of the pictures: %+v", got)
	}
	doc := res.Document
	body, note, text := strings.Index(doc, `<body class="x">`), strings.Index(doc, "Pictures &lt;b&gt;from other sites&lt;/b&gt; were not loaded."), strings.Index(doc, "<p>hi")
	if body < 0 || note < body || text < note {
		t.Errorf("the notice is the first thing in the body:\n%s", doc)
	}
	if strings.Contains(doc, "<b>") {
		t.Errorf("the text of a notice is text, not markup:\n%s", doc)
	}
	if p := problemsIn(doc); len(p) > 0 {
		t.Errorf("%v\n%s", p, doc)
	}
}

func TestANoticeFindsItsPlaceInEveryKindOfMail(t *testing.T) {
	opt := Options{Notice: func(Result) string { return "NOTE" }}
	for _, in := range []string{"just text", "<p>x</p>", "<html><head></head><p>x</p></html>", "<body><p>x</p></body>", "<html><body><p>x</p></body></html>",
		"<body><p>one</p><body><p>two</p></body>"} {
		doc := Render(in, opt).Document
		if n := strings.Count(doc, "NOTE"); n != 1 {
			t.Errorf("%q: the notice is there %d times:\n%s", in, n, doc)
		}
		if note, head := strings.Index(doc, "NOTE"), strings.Index(doc, "</head>"); head >= 0 && note < head {
			t.Errorf("%q: the notice is in the head:\n%s", in, doc)
		}
	}
	if doc := Render("<body><p>one</p><body><p>two</p></body>", opt).Document; strings.Index(doc, "NOTE") > strings.Index(doc, "one") {
		t.Errorf("the first body tag counts:\n%s", doc)
	}
	for _, text := range []string{"", "  \n "} {
		if doc := Render("<p>x</p>", Options{Notice: func(Result) string { return text }}).Document; strings.Contains(doc, "<div style") {
			t.Errorf("a notice without text shows nothing: %q", doc)
		}
	}
}

func TestAHugeMailIsLinear(t *testing.T) {
	// many elements of the kinds that are searched for their end must not be slow
	src := strings.Repeat("<style>a{}</style><script>x</script><p class=a title='b'>text &amp; more</p><!-- c -->", 20000)
	res := Render(src, Options{})
	if len(res.Document) == 0 || strings.Contains(res.Document, "<script") {
		t.Error("the document")
	}
}

var importRe = regexp.MustCompile(`(?i)@import`)

// ourMeta tells the two meta elements that Render writes itself from any other.
func ourMeta(tok token) bool {
	if len(tok.attrs) == 1 && tok.attrs[0].name == "charset" && tok.attrs[0].val == "utf-8" {
		return true
	}
	return len(tok.attrs) == 2 && tok.attrs[0].name == "name" && tok.attrs[0].val == "color-scheme" && tok.attrs[1].name == "content" &&
		(tok.attrs[1].val == "light" || tok.attrs[1].val == "dark")
}

// problemsIn reads a document that Render wrote with the lexer of this package and names everything in it that a document
// of a mail must never hold. What it finds is what a browser would read as well, because both follow the same rules.
func problemsIn(doc string) []string {
	var out []string
	add := func(s string) { out = append(out, s) }
	for _, tok := range lex(doc) {
		switch tok.kind {
		case tokRaw:
			if tok.name != "style" {
				add("raw text of " + tok.name)
			}
			low := strings.ToLower(tok.raw)
			for _, bad := range []string{"expression(", "javascript:", "behavior:", "-moz-binding"} {
				if strings.Contains(low, bad) {
					add("style holds " + bad)
				}
			}
			if importRe.MatchString(tok.raw) {
				add("style holds @import")
			}
			if regexp.MustCompile(`(?i)url\(\s*["']?\s*(https?:|//|cid:|file:|javascript:)`).MatchString(tok.raw) {
				add("style loads an address: " + tok.raw)
			}
		case tokStart:
			if tagsDropped[tok.name] && !(tok.name == "meta" && ourMeta(tok)) {
				add("tag " + tok.name)
			}
			for _, a := range tok.attrs {
				switch {
				case strings.HasPrefix(a.name, "on"):
					add("event attribute " + a.name)
				case a.name == "target":
					// the only target is the one that is added to a link that leaves the document
					if tok.name != "a" || a.val != "_blank" {
						add("attribute target on " + tok.name)
					}
				case a.name == "rel":
					if tok.name != "a" || a.val != "noopener noreferrer" {
						add("attribute rel on " + tok.name)
					}
				case attrsDropped[a.name]:
					add("attribute " + a.name)
				case a.name == "srcset":
					add("srcset")
				case a.name == "href":
					if k, _ := classifyURL(a.val); k != urlHTTP && k != urlMailto && k != urlTel && k != urlFragment {
						add("href " + a.val)
					}
				case attrsPicture[a.name]:
					if k, _ := classifyURL(a.val); k != urlData {
						add(a.name + " " + a.val)
					}
				case a.name == "style":
					low := strings.ToLower(a.val)
					for _, bad := range []string{"expression(", "javascript:", "behavior:"} {
						if strings.Contains(low, bad) {
							add("style attribute holds " + bad)
						}
					}
					if importRe.MatchString(a.val) {
						add("style attribute holds @import")
					}
					if regexp.MustCompile(`(?i)url\(\s*(&quot;|&#34;|["']?)\s*(https?:|//|cid:|file:)`).MatchString(a.val) {
						add("style attribute loads an address")
					}
				}
			}
		case tokText:
			if strings.Contains(strings.ToLower(tok.raw), "<script") {
				add("script in text")
			}
		}
	}
	return out
}

// FuzzRender checks the rule that matters most for any input: nothing that a document of a mail must not hold is ever
// written. Run it for a while with: go test -fuzz FuzzRender -fuzztime 60s ./internal/mailhtml
func FuzzRender(f *testing.F) {
	for _, s := range []string{
		`<p>hi</p>`, `<script>alert(1)</script>`, `<img src=x onerror=alert(1)>`, `<a href="javascript:alert(1)">x</a>`,
		`<style>@import "x";p{background:url(http://a/b)}</style>`, `<img src="cid:a@1">`, `<!-- <script> -->`, "<a href=\"\x01jav\tascript:x\">",
		`<svg><script>a</script></svg>`, `<div style="width:expression(1)">`, `<scr<script>ipt>`, `<<script>>`, `<a/href=javascript:1>`,
	} {
		f.Add(s)
	}
	opt := images(map[string][]byte{"a@1": png1x1})
	opt.Notice = func(r Result) string { return "<b onclick=x>" + strings.Repeat("n", r.Remote%3) + "</b>" } // the box of the notice is checked too
	f.Fuzz(func(t *testing.T, in string) {
		for _, dark := range []bool{false, true} {
			opt.Dark = dark
			doc := Render(in, opt).Document
			if p := problemsIn(doc); len(p) > 0 {
				t.Fatalf("%s\ninput (dark %v): %q\noutput: %q", strings.Join(p, "; "), dark, in, doc)
			}
			if !bytes.Contains([]byte(doc), []byte("<!doctype html>")) {
				t.Fatalf("no doctype: %q", doc)
			}
		}
	})
}
