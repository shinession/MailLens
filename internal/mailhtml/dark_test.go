package mailhtml

import (
	"math"
	"strings"
	"testing"
	"time"
)

func hexOf(t *testing.T, s string) colour {
	t.Helper()
	c, ok := parseColour(s)
	if !ok {
		t.Fatalf("%q is not a colour", s)
	}
	return c
}

func oklch(c colour) (L, chroma, hue float64) {
	L, a, b := toOKLab(c)
	return L, math.Hypot(a, b), math.Atan2(b, a)
}

func TestTheColourNamesAreAllThere(t *testing.T) {
	// 148 names of CSS and the 35 colours of the system that are written into mail
	if got := len(namedColours); got != 148+35 {
		t.Errorf("%d colours, want %d: a name is missing or twice in the table", got, 148+35)
	}
	for name, want := range map[string]string{
		"red": "#ff0000", "navy": "#000080", "rebeccapurple": "#663399", "lightgoldenrodyellow": "#fafad2", "grey": "#808080",
		"gray": "#808080", "darkslategrey": "#2f4f4f", "windowtext": "#000000", "window": "#ffffff", "buttonface": "#f0f0f0",
	} {
		if got := hexOf(t, name).css(); got != want {
			t.Errorf("%s is %s, want %s", name, got, want)
		}
	}
}

func TestColoursAreReadAsAStyleSheetWritesThem(t *testing.T) {
	for in, want := range map[string]string{
		"#fff": "#ffffff", "#FFF": "#ffffff", "#1a2b3c": "#1a2b3c", "#1a2b3c80": "rgba(26,43,60,0.502)", "#f008": "rgba(255,0,0,0.533)",
		"rgb(255, 0, 0)": "#ff0000", "rgb(255 0 0)": "#ff0000", "RGB(0,128,0)": "#008000", "rgb(100%, 0%, 0%)": "#ff0000",
		"rgba(0,0,0,.5)": "rgba(0,0,0,0.5)", "rgb(0 0 0 / 50%)": "rgba(0,0,0,0.5)", "rgb(300,-5,0)": "#ff0000",
		"hsl(0, 100%, 50%)": "#ff0000", "hsl(120deg 100% 25%)": "#008000", "hsla(240,100%,50%,0.25)": "rgba(0,0,255,0.25)",
		"hsl(0.5turn 100% 50%)": "#00ffff", "Navy": "#000080",
	} {
		if got := hexOf(t, in).css(); got != want {
			t.Errorf("%s read as %s, want %s", in, got, want)
		}
	}
	for _, in := range []string{
		"", "transparent", "inherit", "currentcolor", "initial", "none", "auto", "#12", "#12345", "#ggg", "rgb(1,2)", "rgb(1,2,3,4,5)",
		"rgb(var(--x))", "rgb(a,b,c)", "hsl(x,1%,1%)", "Arial", "calc(1px)", "red blue",
	} {
		if c, ok := parseColour(in); ok {
			t.Errorf("%q was read as the colour %s", in, c.css())
		}
	}
}

func TestLegacyColoursAreReadAsABrowserReadsThem(t *testing.T) {
	for in, want := range map[string]string{
		"#FFFFFF": "#ffffff", "FFFFFF": "#ffffff", "ffffff ": "#ffffff", "#fff": "#ffffff", "red": "#ff0000", "Red": "#ff0000",
		"#336699": "#336699",
		// the example of the HTML standard: what is not a colour is still read as one
		"chucknorris": "#c00000",
		// one digit per channel is not doubled
		"ccc": "#0c0c0c",
	} {
		c, ok := legacyColour(in)
		if !ok {
			t.Errorf("%q: not read", in)
			continue
		}
		if got := c.css(); got != want {
			t.Errorf("%q read as %s, want %s", in, got, want)
		}
	}
	for _, in := range []string{"", "  ", "transparent", "TRANSPARENT"} {
		if _, ok := legacyColour(in); ok {
			t.Errorf("%q is no colour", in)
		}
	}
}

func TestOKLabRoundTrips(t *testing.T) {
	for r := 0; r <= 255; r += 17 {
		for g := 0; g <= 255; g += 17 {
			for b := 0; b <= 255; b += 17 {
				c := byteColour(r, g, b, 1)
				L, chroma, hue := oklch(c)
				back := fromOKLCH(L, chroma, hue, 1)
				if channel(back.r) != r || channel(back.g) != g || channel(back.b) != b {
					t.Fatalf("(%d,%d,%d) came back as %s", r, g, b, back.css())
				}
			}
		}
	}
	if L, chroma, _ := oklch(byteColour(255, 255, 255, 1)); math.Abs(L-1) > 1e-3 || chroma > 1e-3 {
		t.Errorf("white is L %.4f, chroma %.4f", L, chroma)
	}
	if L, _, _ := oklch(byteColour(0, 0, 0, 1)); L > 1e-6 {
		t.Errorf("black is L %.4f", L)
	}
}

func TestWhatWasWhiteIsThePageAndWhatWasBlackIsTheText(t *testing.T) {
	white, black := colour{1, 1, 1, 1}, colour{0, 0, 0, 1}
	page := darkColour(white, toneBackground)
	if L, _, _ := oklch(page); L < 0.15 || L > 0.3 {
		t.Errorf("a white background is %s (L %.2f): it must be dark but not black", page.css(), L)
	}
	text := darkColour(black, toneText)
	if c := contrast(text, page); c < 10 || c > 18 {
		t.Errorf("black text on a white page is %s on %s, contrast %.1f: it must be easy to read, not glaring", text.css(), page.css(), c)
	}
	if darkPage != page.css() || darkInk != text.css() {
		t.Errorf("the document starts from %s and %s, a mail that says white and black gets %s and %s", darkPage, darkInk, page.css(), text.css())
	}
	if got := darkColour(white, toneText).css(); got != "#ffffff" {
		t.Errorf("white text stays white, got %s", got)
	}
	if got := darkColour(hexOf(t, "#003366"), toneBackground).css(); got != "#003366" {
		t.Errorf("a navy header is dark already and stays, got %s", got)
	}
	if got := darkColour(black, toneBackground).css(); got != "#000000" {
		t.Errorf("a black background stays, got %s", got)
	}
}

func TestEveryTextColourCanBeReadOnTheDarkPage(t *testing.T) {
	page := hexOf(t, darkPage)
	worst := 100.0
	var worstColour string
	for r := 0; r <= 255; r += 15 {
		for g := 0; g <= 255; g += 15 {
			for b := 0; b <= 255; b += 15 {
				in := byteColour(r, g, b, 1)
				out := darkColour(in, toneText)
				if c := contrast(out, page); c < worst {
					worst, worstColour = c, in.css()+" -> "+out.css()
				}
			}
		}
	}
	if worst < 4.5 {
		t.Errorf("a text colour is hard to read on the page: %s has contrast %.2f", worstColour, worst)
	}
}

func TestEveryBackgroundIsDarkAndEveryBorderIsSeen(t *testing.T) {
	page := hexOf(t, darkPage)
	for r := 0; r <= 255; r += 15 {
		for g := 0; g <= 255; g += 15 {
			for b := 0; b <= 255; b += 15 {
				in := byteColour(r, g, b, 1)
				bg := darkColour(in, toneBackground)
				if L, _, _ := oklch(bg); L > bgPivot+0.01 {
					t.Fatalf("the background %s is still light as %s (L %.2f)", in.css(), bg.css(), L)
				}
				if border := darkColour(in, toneBorder); contrast(border, page) < 1.1 {
					t.Fatalf("the border %s cannot be seen on the page as %s", in.css(), border.css())
				}
			}
		}
	}
}

func TestTheHueOfAColourIsKept(t *testing.T) {
	for _, in := range []string{"#c00000", "#0563c1", "#00b050", "#ffc000", "#7030a0", "#ff6600", "#1f497d", "#92d050"} {
		c := hexOf(t, in)
		_, chroma, hue := oklch(c)
		for _, tn := range []tone{toneText, toneBackground, toneBorder} {
			out := darkColour(c, tn)
			_, oc, oh := oklch(out)
			if oc < 0.02 {
				continue // too grey to have a hue worth comparing
			}
			d := math.Abs(oh - hue)
			if d > math.Pi {
				d = 2*math.Pi - d
			}
			if d > 6*math.Pi/180 {
				t.Errorf("%s as tone %d is %s: the hue moved by %.1f degrees (chroma %.2f -> %.2f)", in, tn, out.css(), d*180/math.Pi, chroma, oc)
			}
		}
	}
}

func TestAlphaIsKept(t *testing.T) {
	if got := darkColour(hexOf(t, "rgba(255,255,255,0.8)"), toneBackground).css(); !strings.HasPrefix(got, "rgba(") || !strings.HasSuffix(got, ",0.8)") {
		t.Errorf("the transparency of a background is kept, got %s", got)
	}
}

func darkCSS(css string) string { return (&darker{}).css(css) }

func conv(t *testing.T, in string, tn tone) string {
	t.Helper()
	return darkColour(hexOf(t, in), tn).css()
}

func TestTheColoursOfAStyleAreChangedByWhatTheyAreFor(t *testing.T) {
	txt, bg, bd := conv(t, "#000000", toneText), conv(t, "#ffffff", toneBackground), conv(t, "#cccccc", toneBorder)
	for name, c := range map[string]struct{ in, want string }{
		"text":                 {"color:#000000", "color:" + txt},
		"text, short":          {"color:#000", "color:" + txt},
		"text, upper case":     {"COLOR:#000000", "COLOR:" + txt},
		"background":           {"background-color:#ffffff", "background-color:" + bg},
		"background shorthand": {"background:#ffffff url(x.png) no-repeat", "background:" + bg + " url(x.png) no-repeat"},
		"border shorthand":     {"border:1px solid #cccccc", "border:1px solid " + bd},
		"border side":          {"border-top:solid #cccccc 1.0pt", "border-top:solid " + bd + " 1.0pt"},
		"border colour":        {"border-bottom-color:#cccccc", "border-bottom-color:" + bd},
		"several":              {"color:#000000;background:#ffffff;border:1px solid #cccccc", "color:" + txt + ";background:" + bg + ";border:1px solid " + bd},
		"important":            {"color:#000000 !important", "color:" + txt + " !important"},
		"spaces":               {"color :  #000000 ;", "color :  " + txt + " ;"},
		"name":                 {"color:black", "color:" + txt},
		"system colour":        {"border:solid windowtext 1pt", "border:solid " + conv(t, "#000000", toneBorder) + " 1pt"},
		"function":             {"color:rgb(0,0,0)", "color:" + txt},
		"gradient":             {"background:linear-gradient(to right,#ffffff 0%,#cccccc 100%)", "background:linear-gradient(to right," + bg + " 0%," + conv(t, "#cccccc", toneBackground) + " 100%)"},
	} {
		if got := darkCSS(c.in); got != c.want {
			t.Errorf("%s:\n in   %s\n got  %s\n want %s", name, c.in, got, c.want)
		}
	}
}

func TestWhatIsNoColourOrNotThePlaceOfOneIsLeftAlone(t *testing.T) {
	for name, in := range map[string]string{
		"keywords":         "color:inherit;background:transparent;border-color:currentcolor;background-color:initial",
		"another property": "font-family:Red Hat,Arial;margin:0 auto;width:100%;mso-border-alt:solid windowtext .5pt;mso-themecolor:text1;mso-color-alt:windowtext",
		"shadows":          "box-shadow:0 0 5px #000000;text-shadow:1px 1px #ffffff",
		"a picture":        `background:url("data:image/png;base64,iVBORw0KGgo=#fff")`,
		"a string":         `content:"color:#000000"`,
		"a comment":        "/* color:#000000 */ margin:0",
		"a selector":       "a:hover{margin:0}td:first-child{margin:0}p.MsoNormal,li.MsoNormal{margin:0cm}",
		"a media query":    "@media (max-width:600px){td{margin:0}}",
		"an unreadable":    "color:rgb(var(--x));background:#12;border:1px solid foo",
		"a variable":       "color:var(--text,#000)",
	} {
		got := darkCSS(in)
		if name == "a variable" {
			// the fallback of a variable is a colour like any other
			if want := "color:var(--text," + conv(t, "#000000", toneText) + ")"; got != want {
				t.Errorf("%s: got %s, want %s", name, got, want)
			}
			continue
		}
		if got != in {
			t.Errorf("%s was changed:\n in  %s\n out %s", name, in, got)
		}
	}
}

func TestAStyleSheetIsReadRuleByRule(t *testing.T) {
	in := `<!--
/* Style Definitions */
p.MsoNormal, li.MsoNormal
	{margin:0cm; font-size:11.0pt; color:#000000;}
a:link, span.MsoHyperlink
	{color:#0563C1;}
@media (prefers-color-scheme: dark){ body{background:#ffffff} td{color:#222222} }
table.x td{border:1pt solid windowtext;background:#F2F2F2}
-->`
	got := darkCSS(in)
	for _, want := range []string{
		"color:" + conv(t, "#000000", toneText), "color:" + conv(t, "#0563c1", toneText), "background:" + conv(t, "#ffffff", toneBackground),
		"color:" + conv(t, "#222222", toneText), "border:1pt solid " + conv(t, "#000000", toneBorder), "background:" + conv(t, "#f2f2f2", toneBackground),
		"p.MsoNormal, li.MsoNormal", "a:link, span.MsoHyperlink", "@media (prefers-color-scheme: dark){", "<!--", "-->", "margin:0cm; font-size:11.0pt;",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the sheet lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(strings.ToLower(got), "#0563c1;") || strings.Contains(got, "#F2F2F2") || strings.Contains(got, "windowtext") {
		t.Errorf("an original colour is left:\n%s", got)
	}
}

func TestTheColoursOfOldHTMLAreChanged(t *testing.T) {
	d := &darker{}
	for _, c := range []struct{ tag, attr, in, want string }{
		{"td", "bgcolor", "#FFFFFF", conv(t, "#ffffff", toneBackground)},
		{"table", "bgcolor", "FFFFCC", conv(t, "#ffffcc", toneBackground)},
		{"font", "color", "#000000", conv(t, "#000000", toneText)},
		{"font", "color", "red", conv(t, "#ff0000", toneText)},
		{"body", "text", "black", conv(t, "#000000", toneText)},
		{"body", "link", "#0000FF", conv(t, "#0000ff", toneText)},
		{"table", "bordercolor", "#000000", conv(t, "#000000", toneBorder)},
		{"hr", "color", "#CCCCCC", conv(t, "#cccccc", toneBorder)},
		// not a colour here, or not a colour at all
		{"div", "color", "red", "red"},
		{"td", "bgcolor", "transparent", "transparent"},
		{"td", "bgcolor", "", ""},
		{"td", "width", "100", "100"},
		{"p", "text", "#000000", "#000000"},
	} {
		if got := d.attribute(c.tag, c.attr, c.in); got != c.want {
			t.Errorf("<%s %s=%q>: got %q, want %q", c.tag, c.attr, c.in, got, c.want)
		}
	}
}

const wordLikeMail = `<html><head><style>
p.MsoNormal{margin:0cm;color:#1F497D}
a:link{color:#0563C1}
</style></head>
<body bgcolor="#FFFFFF" text="#000000" link="#0000FF" style="background:#ffffff">
<table bgcolor="#F2F2F2" border="1" bordercolor="#CCCCCC" style="border:solid windowtext 1pt"><tr>
<td bgcolor="#003366"><font color="#FFFFFF">Header</font></td>
<td style="background:#FFFFCC;color:#000000"><p class="MsoNormal">Text <a href="https://example.com/">link</a></p></td>
</tr></table>
<img src="cid:logo@1" width="10">
</body></html>`

func TestADarkMailIsWrittenForADarkPage(t *testing.T) {
	opt := images(map[string][]byte{"logo@1": png1x1})
	light, dark := Render(wordLikeMail, opt), func() Result { o := opt; o.Dark = true; return Render(wordLikeMail, o) }()

	for _, want := range []string{
		`<meta name="color-scheme" content="dark">`, "html{background:" + darkPage + ";color:" + darkInk + ";color-scheme:dark}", "a{color:" + darkLink + "}",
		`<body bgcolor="` + conv(t, "#ffffff", toneBackground) + `" text="` + conv(t, "#000000", toneText) + `" link="` + conv(t, "#0000ff", toneText) + `"`,
		`<table bgcolor="` + conv(t, "#f2f2f2", toneBackground) + `"`, `bordercolor="` + conv(t, "#cccccc", toneBorder) + `"`,
		`<td bgcolor="#003366">`, `<font color="#ffffff">`,
		`style="background:` + conv(t, "#ffffcc", toneBackground) + `;color:` + conv(t, "#000000", toneText) + `"`,
		"p.MsoNormal{margin:0cm;color:" + conv(t, "#1f497d", toneText) + "}", "a:link{color:" + conv(t, "#0563c1", toneText) + "}",
	} {
		if !strings.Contains(dark.Document, want) {
			t.Errorf("the dark document lacks %q:\n%s", want, dark.Document)
		}
	}
	if strings.Contains(light.Document, "content=\"dark\"") || !strings.Contains(light.Document, `<td bgcolor="#003366">`) ||
		!strings.Contains(light.Document, `bgcolor="#FFFFFF"`) || !strings.Contains(light.Document, "a{color:#0563c1}") {
		t.Errorf("a mail on the white page is written as it always was:\n%s", light.Document)
	}
	// the pictures are the same on both pages: they are not colours
	if light.Pictures != 1 || dark.Pictures != 1 || strings.Count(light.Document, "data:image/png;base64,") != 1 || strings.Count(dark.Document, "data:image/png;base64,") != 1 {
		t.Errorf("pictures: light %d, dark %d", light.Pictures, dark.Pictures)
	}
	if p := problemsIn(dark.Document); len(p) > 0 {
		t.Errorf("the dark document holds what no document of a mail may hold: %v", p)
	}
}

func TestTheNoticeBoxFitsTheDarkPage(t *testing.T) {
	notice := func(Result) string { return "pictures not loaded" }
	dark := Render(`<p>x</p>`, Options{Dark: true, Notice: notice}).Document
	light := Render(`<p>x</p>`, Options{Notice: notice}).Document
	if !strings.Contains(dark, noticeOpenDark) || strings.Contains(dark, noticeOpen) || !strings.Contains(light, noticeOpen) || strings.Contains(light, noticeOpenDark) {
		t.Errorf("light:\n%s\ndark:\n%s", light, dark)
	}
}

func TestADarkMailWithHostileColoursIsStillSafe(t *testing.T) {
	for name, in := range map[string]string{
		"a function that never closes": `<div style="color:rgb(0,0,0;background:#fff">x</div>`,
		"a string that never closes":   `<div style="color:#000;content:'abc">x</div>`,
		"a comment that never closes":  `<div style="color:#000/* x">x</div>`,
		"a bracket":                    `<style>p{color:#000}}}{{{background:#fff</style>`,
		"a style that closes the tag":  `<style>p{background:#fff}</style><img src=x onerror=alert(1)></style>`,
		"colours in a url":             `<div style="background:url(javascript:alert(#fff))">x</div>`,
		"a bgcolor with markup":        `<td bgcolor='"><script>alert(1)</script>'>x</td>`,
		"a font colour with a quote":   `<font color='red" onmouseover="alert(1)'>x</font>`,
	} {
		doc := Render(in, Options{Dark: true}).Document
		if p := problemsIn(doc); len(p) > 0 {
			t.Errorf("%s: %v\ninput:  %s\noutput: %s", name, p, in, doc)
		}
	}
}

func TestADarkMailIsFastEvenWhenItIsLarge(t *testing.T) {
	var b strings.Builder
	b.WriteString("<html><head><style>")
	for i := 0; i < 4000; i++ {
		b.WriteString("p.c" + string(rune('a'+i%26)) + "{color:#112233;background:#ffeedd;border:1px solid #cccccc;margin:0}\n")
	}
	b.WriteString("</style></head><body>")
	for i := 0; i < 20000; i++ {
		b.WriteString(`<td bgcolor="#FFFFFF" style="color:#000000;background:#f2f2f2"><font color="#333333">cell</font></td>`)
	}
	b.WriteString("</body></html>")
	start := time.Now()
	doc := Render(b.String(), Options{Dark: true}).Document
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a mail of %d KB took %s", len(b.String())/1024, took)
	}
	if strings.Contains(doc, "#FFFFFF") || strings.Contains(doc, "#f2f2f2;") {
		t.Errorf("an original colour is left in the large mail")
	}
}
