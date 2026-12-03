package mailhtml

// The dark version of a mail. A mail is written for a white page: dark text, light panels, a few colours of the sender.
// In the dark theme of the page it is shown the way a dark mode of a mail program shows it: every colour that the mail
// sets is changed, one by one, by what it is used for. Light backgrounds become dark, dark text becomes light, borders
// stay visible, and a colour that already suits a dark page (white text, a navy header) stays as it is. The hue is kept,
// so that the colours of a company are still its colours. Pictures are not touched.
//
// The change is made in OKLab, where the lightness of a colour is what a person sees and the hue does not move when the
// lightness does. It needs nothing but the colour itself, so the same colour is changed the same way wherever it stands
// (a style sheet, a style attribute, a bgcolor, a font tag), and the text and the background of one element always
// agree with each other.

import (
	"math"
	"strconv"
	"strings"
)

// colour is an sRGB colour, each channel from 0 to 1 as it is written in CSS (not linear), with its alpha.
type colour struct {
	r, g, b, a float64
}

// tone is what a colour is used for.
type tone int

const (
	toneText tone = iota
	toneBackground
	toneBorder
)

// The lightness (OKLab L, 0 is black and 1 is white) that each use of a colour ends up at.
const (
	// A background lighter than bgPivot is folded down below it (white lands at about #222222); a darker one stays as it is.
	bgPivot = 0.50
	bgSlope = 0.50
	// Text darker than textPivot is lifted above it (black lands at about #e4e4e4); lighter text stays.
	textPivot = 0.66
	textSlope = 0.50
	textMax   = 0.92
	// A border lands between borderBase (a white one) and borderBase+borderSlope (a black one), so it is seen on the
	// dark page whatever colour it had.
	borderBase  = 0.32
	borderSlope = 0.25
	// A colour that is made darker (a light background, a border) is a little less saturated than it was: a light yellow
	// is a dark olive, not a glowing one.
	subdue = 0.9
)

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func linearToSRGB(c float64) float64 {
	if c <= 0.0031308 {
		return 12.92 * c
	}
	return 1.055*math.Pow(c, 1/2.4) - 0.055
}

// toOKLab returns the lightness, and the two colour axes a and b, of an sRGB colour.
func toOKLab(c colour) (L, a, b float64) {
	r, g, bl := srgbToLinear(c.r), srgbToLinear(c.g), srgbToLinear(c.b)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*bl)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*bl)
	s := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*bl)
	return 0.2104542553*l + 0.7936177850*m - 0.0040720468*s,
		1.9779984951*l - 2.4285922050*m + 0.4505937099*s,
		0.0259040371*l + 0.7827717662*m - 0.8086757660*s
}

// fromOKLab returns the linear sRGB channels of an OKLab colour; they may lie outside 0 to 1 for a colour that no screen shows.
func fromOKLab(L, a, b float64) (r, g, bl float64) {
	l := L + 0.3963377774*a + 0.2158037573*b
	m := L - 0.1055613458*a - 0.0638541728*b
	s := L - 0.0894841775*a - 1.2914855480*b
	l, m, s = l*l*l, m*m*m, s*s*s
	return +4.0767416621*l - 3.3077115913*m + 0.2309699292*s,
		-1.2684380046*l + 2.6097574011*m - 0.3413193965*s,
		-0.0041960863*l - 0.7034186147*m + 1.7076147010*s
}

func inGamut(r, g, b float64) bool {
	const e = 1e-4
	return r >= -e && r <= 1+e && g >= -e && g <= 1+e && b >= -e && b <= 1+e
}

func clamp01(v float64) float64 { return math.Min(1, math.Max(0, v)) }

// fromOKLCH makes an sRGB colour of the given lightness, chroma and hue. A colour that the screen cannot show loses chroma
// (never hue or lightness) until it can.
func fromOKLCH(L, chroma, hue, alpha float64) colour {
	L = clamp01(L)
	ca, sa := math.Cos(hue), math.Sin(hue)
	if r, g, b := fromOKLab(L, chroma*ca, chroma*sa); !inGamut(r, g, b) {
		lo, hi := 0.0, chroma
		for i := 0; i < 24; i++ {
			mid := (lo + hi) / 2
			if r, g, b := fromOKLab(L, mid*ca, mid*sa); inGamut(r, g, b) {
				lo = mid
			} else {
				hi = mid
			}
		}
		chroma = lo
	}
	r, g, b := fromOKLab(L, chroma*ca, chroma*sa)
	return colour{linearToSRGB(clamp01(r)), linearToSRGB(clamp01(g)), linearToSRGB(clamp01(b)), alpha}
}

// minTextContrast is the contrast (WCAG) that text keeps against the dark page, whatever its hue: a blue or a purple of
// the same lightness as a grey is a good deal darker for the eye. It is a little above the 4.5 that WCAG asks, which the
// rounding of the colour to eight bits must not eat.
const minTextContrast = 4.7

// luminance is the relative luminance of a colour, the number that a contrast ratio is made of.
func luminance(c colour) float64 {
	return 0.2126*srgbToLinear(c.r) + 0.7152*srgbToLinear(c.g) + 0.0722*srgbToLinear(c.b)
}

// contrast is the contrast ratio of two colours, from 1 (the same) to 21 (black on white).
func contrast(a, b colour) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// darkBackground is a colour that is used as a background, for the dark page: light ones are folded down, dark ones stay.
func darkBackground(c colour) colour {
	L, a, b := toOKLab(c)
	if L <= bgPivot {
		return c // dark already
	}
	return fromOKLCH(bgPivot-(L-bgPivot)*bgSlope, math.Hypot(a, b)*subdue, math.Atan2(b, a), c.a)
}

// pageColour is what a white page becomes: the colour of the page behind a dark mail.
var pageColour = darkBackground(colour{1, 1, 1, 1})

// darkText is a colour that is used for text, for the dark page: dark ones are lifted, light ones stay, and none is left that
// is hard to read on the page.
func darkText(c colour) colour {
	L, a, b := toOKLab(c)
	chroma, hue := math.Hypot(a, b), math.Atan2(b, a)
	nl, out := L, c
	if L < textPivot {
		nl = math.Min(textPivot+(textPivot-L)*textSlope, textMax)
		out = fromOKLCH(nl, chroma, hue, c.a)
	}
	for nl < textMax && contrast(out, pageColour) < minTextContrast {
		nl = math.Min(nl+0.01, textMax)
		out = fromOKLCH(nl, chroma, hue, c.a)
	}
	return out
}

// darkColour is the colour to show for c on the dark page, by what it is used for.
func darkColour(c colour, t tone) colour {
	switch t {
	case toneText:
		return darkText(c)
	case toneBackground:
		return darkBackground(c)
	}
	L, a, b := toOKLab(c) // a border
	return fromOKLCH(borderBase+(1-L)*borderSlope, math.Hypot(a, b)*subdue, math.Atan2(b, a), c.a)
}

func channel(v float64) int { return int(math.Round(clamp01(v) * 255)) }

// css writes a colour the way a style sheet does: #rrggbb, or rgba() for one that is not opaque.
func (c colour) css() string {
	const hex = "0123456789abcdef"
	r, g, b := channel(c.r), channel(c.g), channel(c.b)
	if c.a >= 0.999 {
		return string([]byte{'#', hex[r>>4], hex[r&15], hex[g>>4], hex[g&15], hex[b>>4], hex[b&15]})
	}
	return "rgba(" + strconv.Itoa(r) + "," + strconv.Itoa(g) + "," + strconv.Itoa(b) + "," +
		strconv.FormatFloat(math.Round(c.a*1000)/1000, 'f', -1, 64) + ")"
}

// ---- reading colours ----

func hexVal(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func isHex(c byte) bool { return hexVal(c) >= 0 }

func byteColour(r, g, b int, a float64) colour {
	return colour{float64(r) / 255, float64(g) / 255, float64(b) / 255, a}
}

// parseHex reads #rgb, #rgba, #rrggbb and #rrggbbaa.
func parseHex(s string) (colour, bool) {
	if len(s) < 2 || s[0] != '#' {
		return colour{}, false
	}
	d := s[1:]
	for i := 0; i < len(d); i++ {
		if !isHex(d[i]) {
			return colour{}, false
		}
	}
	v := func(i int) int { return hexVal(d[i]) }
	switch len(d) {
	case 3, 4:
		a := 1.0
		if len(d) == 4 {
			a = float64(v(3)*17) / 255
		}
		return byteColour(v(0)*17, v(1)*17, v(2)*17, a), true
	case 6, 8:
		a := 1.0
		if len(d) == 8 {
			a = float64(v(6)*16+v(7)) / 255
		}
		return byteColour(v(0)*16+v(1), v(2)*16+v(3), v(4)*16+v(5), a), true
	}
	return colour{}, false
}

// number reads a CSS number. A plain number is returned as it is, a percentage as a fraction of 1 (50% is 0.5) with pct set.
func number(s string) (v float64, pct, ok bool) {
	if strings.HasSuffix(s, "%") {
		f, err := strconv.ParseFloat(s[:len(s)-1], 64)
		return f / 100, true, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, false, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
}

// parseFunction reads rgb(), rgba(), hsl() and hsla(), in the old form with commas and the new one with spaces and a slash.
func parseFunction(s string) (colour, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 || !strings.HasSuffix(s, ")") {
		return colour{}, false
	}
	name := strings.ToLower(strings.TrimSpace(s[:open]))
	args := strings.FieldsFunc(s[open+1:len(s)-1], func(r rune) bool { return r == ',' || r == '/' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(args) != 3 && len(args) != 4 {
		return colour{}, false
	}
	alpha := 1.0
	if len(args) == 4 {
		v, _, ok := number(args[3])
		if !ok {
			return colour{}, false
		}
		alpha = clamp01(v)
	}
	switch name {
	case "rgb", "rgba":
		var ch [3]float64
		for i := 0; i < 3; i++ {
			v, pct, ok := number(args[i])
			if !ok {
				return colour{}, false
			}
			if pct {
				ch[i] = clamp01(v)
			} else {
				ch[i] = clamp01(v / 255)
			}
		}
		return colour{ch[0], ch[1], ch[2], alpha}, true
	case "hsl", "hsla":
		h := args[0]
		scale := 1.0 // the number of degrees in the unit
		switch {
		case strings.HasSuffix(h, "deg"):
			h = h[:len(h)-3]
		case strings.HasSuffix(h, "grad"):
			h, scale = h[:len(h)-4], 0.9
		case strings.HasSuffix(h, "rad"):
			h, scale = h[:len(h)-3], 180/math.Pi
		case strings.HasSuffix(h, "turn"):
			h, scale = h[:len(h)-4], 360
		}
		hv, _, ok := number(h)
		if !ok {
			return colour{}, false
		}
		sv, _, ok1 := number(args[1])
		lv, _, ok2 := number(args[2])
		if !ok1 || !ok2 {
			return colour{}, false
		}
		// the saturation and the lightness are percentages; a number without the sign is taken the same way
		if !strings.HasSuffix(args[1], "%") {
			sv /= 100
		}
		if !strings.HasSuffix(args[2], "%") {
			lv /= 100
		}
		r, g, b := hslToRGB(math.Mod(math.Mod(hv*scale, 360)+360, 360), clamp01(sv), clamp01(lv))
		return colour{r, g, b, alpha}, true
	}
	return colour{}, false
}

func hslToRGB(h, s, l float64) (r, g, b float64) {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return r + m, g + m, b + m
}

// namedColours are the 148 colour names of CSS.
var namedColours = func() map[string]colour {
	const table = `aliceblue f0f8ff antiquewhite faebd7 aqua 00ffff aquamarine 7fffd4 azure f0ffff beige f5f5dc bisque ffe4c4
black 000000 blanchedalmond ffebcd blue 0000ff blueviolet 8a2be2 brown a52a2a burlywood deb887 cadetblue 5f9ea0
chartreuse 7fff00 chocolate d2691e coral ff7f50 cornflowerblue 6495ed cornsilk fff8dc crimson dc143c cyan 00ffff
darkblue 00008b darkcyan 008b8b darkgoldenrod b8860b darkgray a9a9a9 darkgreen 006400 darkgrey a9a9a9 darkkhaki bdb76b
darkmagenta 8b008b darkolivegreen 556b2f darkorange ff8c00 darkorchid 9932cc darkred 8b0000 darksalmon e9967a
darkseagreen 8fbc8f darkslateblue 483d8b darkslategray 2f4f4f darkslategrey 2f4f4f darkturquoise 00ced1
darkviolet 9400d3 deeppink ff1493 deepskyblue 00bfff dimgray 696969 dimgrey 696969 dodgerblue 1e90ff firebrick b22222
floralwhite fffaf0 forestgreen 228b22 fuchsia ff00ff gainsboro dcdcdc ghostwhite f8f8ff gold ffd700 goldenrod daa520
gray 808080 green 008000 greenyellow adff2f grey 808080 honeydew f0fff0 hotpink ff69b4 indianred cd5c5c indigo 4b0082
ivory fffff0 khaki f0e68c lavender e6e6fa lavenderblush fff0f5 lawngreen 7cfc00 lemonchiffon fffacd lightblue add8e6
lightcoral f08080 lightcyan e0ffff lightgoldenrodyellow fafad2 lightgray d3d3d3 lightgreen 90ee90 lightgrey d3d3d3
lightpink ffb6c1 lightsalmon ffa07a lightseagreen 20b2aa lightskyblue 87cefa lightslategray 778899
lightslategrey 778899 lightsteelblue b0c4de lightyellow ffffe0 lime 00ff00 limegreen 32cd32 linen faf0e6 magenta ff00ff
maroon 800000 mediumaquamarine 66cdaa mediumblue 0000cd mediumorchid ba55d3 mediumpurple 9370db mediumseagreen 3cb371
mediumslateblue 7b68ee mediumspringgreen 00fa9a mediumturquoise 48d1cc mediumvioletred c71585 midnightblue 191970
mintcream f5fffa mistyrose ffe4e1 moccasin ffe4b5 navajowhite ffdead navy 000080 oldlace fdf5e6 olive 808000
olivedrab 6b8e23 orange ffa500 orangered ff4500 orchid da70d6 palegoldenrod eee8aa palegreen 98fb98
paleturquoise afeeee palevioletred db7093 papayawhip ffefd5 peachpuff ffdab9 peru cd853f pink ffc0cb plum dda0dd
powderblue b0e0e6 purple 800080 rebeccapurple 663399 red ff0000 rosybrown bc8f8f royalblue 4169e1 saddlebrown 8b4513
salmon fa8072 sandybrown f4a460 seagreen 2e8b57 seashell fff5ee sienna a0522d silver c0c0c0 skyblue 87ceeb
slateblue 6a5acd slategray 708090 slategrey 708090 snow fffafa springgreen 00ff7f steelblue 4682b4 tan d2b48c
teal 008080 thistle d8bfd8 tomato ff6347 turquoise 40e0d0 violet ee82ee wheat f5deb3 white ffffff whitesmoke f5f5f5
yellow ffff00 yellowgreen 9acd32
` +
		// the colours of the system that Word and Outlook write (windowtext is in nearly every table of a Word mail)
		`windowtext 000000 window ffffff buttonface f0f0f0 buttontext 000000 buttonshadow a0a0a0 buttonhighlight ffffff
graytext 808080 highlight 3399ff highlighttext ffffff captiontext 000000 infotext 000000 infobackground ffffe1
menu f0f0f0 menutext 000000 scrollbar c8c8c8 threedface f0f0f0 threedshadow a0a0a0 threeddarkshadow 696969
threedhighlight ffffff threedlightshadow e3e3e3 activeborder b4b4b4 inactiveborder f4f7fc activecaption 99b4d1
inactivecaption bfcddb appworkspace ababab canvas ffffff canvastext 000000 linktext 0000ee visitedtext 551a8b
activetext ff0000 field ffffff fieldtext 000000 buttonborder 767676 mark ffff00 marktext 000000`
	f := strings.Fields(table)
	out := make(map[string]colour, len(f)/2)
	for i := 0; i+1 < len(f); i += 2 {
		c, ok := parseHex("#" + f[i+1])
		if !ok {
			panic("mailhtml: bad colour " + f[i])
		}
		out[f[i]] = c
	}
	return out
}()

// parseColour reads one colour as a style sheet writes it: a name, #hex, rgb(), rgba(), hsl() or hsla(). Words that are
// no colour (transparent, inherit, currentcolor, a font name) and everything it does not understand are not a colour.
func parseColour(s string) (colour, bool) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return colour{}, false
	case s[0] == '#':
		return parseHex(s)
	case strings.IndexByte(s, '(') > 0:
		return parseFunction(s)
	}
	c, ok := namedColours[strings.ToLower(s)]
	return c, ok
}

// legacyColour reads the colour of an attribute of old HTML (bgcolor, text, color of a font) the way a browser does (the
// "rules for parsing a legacy colour value" of the HTML standard), which is more generous than a style sheet: "FFFFFF"
// without the sign is white, and a text that is no colour at all is still a colour of some kind, so the colour that is
// changed is the one that was shown. Only an empty text and "transparent" are no colour.
func legacyColour(s string) (colour, bool) {
	s = strings.TrimFunc(s, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\f' || r == '\r' })
	if s == "" || strings.EqualFold(s, "transparent") {
		return colour{}, false
	}
	if c, ok := namedColours[strings.ToLower(s)]; ok {
		return c, true
	}
	if len(s) == 4 && s[0] == '#' {
		if c, ok := parseHex(s); ok {
			return c, true
		}
	}
	// a character outside the basic plane counts as two digits, the first 128 characters are looked at, the sign is dropped,
	// and what is not a hex digit is a zero
	var d []byte
	for _, r := range s {
		if len(d) >= 128 {
			break
		}
		switch {
		case r > 0xFFFF:
			d = append(d, '0', '0')
		case r < 0x80 && isHex(byte(r)):
			d = append(d, byte(r))
		default:
			d = append(d, '0')
		}
	}
	if s[0] == '#' {
		d = d[1:] // the sign was turned into a zero above
	}
	for len(d) == 0 || len(d)%3 != 0 {
		d = append(d, '0')
	}
	n := len(d) / 3
	comp := [3][]byte{d[:n], d[n : 2*n], d[2*n:]}
	if n > 8 {
		for i := range comp {
			comp[i] = comp[i][n-8:]
		}
		n = 8
	}
	for n > 2 && comp[0][0] == '0' && comp[1][0] == '0' && comp[2][0] == '0' {
		for i := range comp {
			comp[i] = comp[i][1:]
		}
		n--
	}
	if n > 2 {
		for i := range comp {
			comp[i] = comp[i][:2]
		}
	}
	var v [3]int
	for i := range comp {
		for _, h := range comp[i] {
			v[i] = v[i]*16 + hexVal(h)
		}
	}
	return byteColour(v[0], v[1], v[2], 1), true
}

// ---- finding the colours of a style ----

// propTone says which properties hold a colour, and what it is used for. A shorthand (background, border) holds other
// words as well; only what reads as a colour is changed.
var propTone = map[string]tone{
	"color": toneText, "-webkit-text-fill-color": toneText, "-webkit-text-stroke-color": toneText,
	"text-decoration-color": toneText, "text-emphasis-color": toneText, "caret-color": toneText,

	"background": toneBackground, "background-color": toneBackground, "background-image": toneBackground,

	"border": toneBorder, "border-color": toneBorder,
	"border-top": toneBorder, "border-right": toneBorder, "border-bottom": toneBorder, "border-left": toneBorder,
	"border-top-color": toneBorder, "border-right-color": toneBorder, "border-bottom-color": toneBorder, "border-left-color": toneBorder,
	"border-block": toneBorder, "border-block-color": toneBorder, "border-inline": toneBorder, "border-inline-color": toneBorder,
	"outline": toneBorder, "outline-color": toneBorder, "column-rule": toneBorder, "column-rule-color": toneBorder,
}

// attrTone says whether an attribute of an element is a colour, and what it is used for.
func attrTone(tag, attr string) (tone, bool) {
	switch attr {
	case "bgcolor":
		return toneBackground, true
	case "text", "link", "vlink", "alink":
		return toneText, tag == "body"
	case "color":
		switch tag {
		case "font", "basefont":
			return toneText, true
		case "hr":
			return toneBorder, true
		}
	case "bordercolor", "bordercolorlight", "bordercolordark":
		return toneBorder, true
	}
	return 0, false
}

func isIdentChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c >= 0x80 || c == '\\'
}

func isIdentStart(s string, i int) bool {
	c := s[i]
	switch {
	case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' || c >= 0x80 || c == '\\':
		return true
	case c == '-':
		return i+1 < len(s) && (s[i+1] == '-' || s[i+1] >= 'a' && s[i+1] <= 'z' || s[i+1] >= 'A' && s[i+1] <= 'Z' || s[i+1] == '_')
	}
	return false
}

// skipString returns the index after the string that starts at i (an unclosed string runs to the end of the text).
func skipString(s string, i int) int {
	q := s[i]
	for j := i + 1; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
		case q:
			return j + 1
		}
	}
	return len(s)
}

// skipComment returns the index after the comment that starts at i, which is the slash of "/*".
func skipComment(s string, i int) int {
	if end := strings.Index(s[i+2:], "*/"); end >= 0 {
		return i + 2 + end + 2
	}
	return len(s)
}

// matchParen returns the index of the parenthesis that closes the one at open, or -1 when there is none.
func matchParen(s string, open int) int {
	depth := 0
	for i := open; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				return i
			}
		case '"', '\'':
			i = skipString(s, i) - 1
		case '/':
			if i+1 < len(s) && s[i+1] == '*' {
				i = skipComment(s, i) - 1
			}
		}
	}
	return -1
}

// darker keeps what was worked out for a colour, per use: a mail repeats a few colours thousands of times.
type darker struct {
	memo map[string]string
}

func (d *darker) colour(text string, t tone) (string, bool) {
	key := string(rune('0'+t)) + text
	if v, ok := d.memo[key]; ok {
		return v, v != ""
	}
	out := ""
	if c, ok := parseColour(text); ok {
		out = darkColour(c, t).css()
	}
	if d.memo == nil {
		d.memo = map[string]string{}
	}
	d.memo[key] = out
	return out, out != ""
}

// value changes the colours of the value of a property: the words and functions of it that are colours, wherever they
// stand (the colour of a border in "1px solid red", the stops of a gradient). What is inside url() and strings is left alone.
func (d *darker) value(v string, t tone) string {
	var b strings.Builder
	last := 0
	for i := 0; i < len(v); {
		c := v[i]
		switch {
		case c == '"' || c == '\'':
			i = skipString(v, i)
		case c == '/' && i+1 < len(v) && v[i+1] == '*':
			i = skipComment(v, i)
		case c == '#':
			j := i + 1
			for j < len(v) && isHex(v[j]) {
				j++
			}
			if out, ok := d.colour(v[i:j], t); ok {
				b.WriteString(v[last:i])
				b.WriteString(out)
				last = j
			}
			i = j
		case isIdentStart(v, i):
			j := i
			for j < len(v) && isIdentChar(v[j]) {
				j++
			}
			if j < len(v) && v[j] == '(' {
				end := matchParen(v, j)
				switch strings.ToLower(v[i:j]) {
				case "rgb", "rgba", "hsl", "hsla":
					if end < 0 {
						i = len(v)
						break
					}
					if out, ok := d.colour(v[i:end+1], t); ok {
						b.WriteString(v[last:i])
						b.WriteString(out)
						last = end + 1
					}
					i = end + 1
				case "url":
					if end < 0 {
						i = len(v)
					} else {
						i = end + 1
					}
				default:
					i = j + 1 // the arguments of another function (a gradient, var(), calc()) are read like the rest
				}
				break
			}
			if out, ok := d.colour(v[i:j], t); ok {
				b.WriteString(v[last:i])
				b.WriteString(out)
				last = j
			}
			i = j
		default:
			i++
		}
	}
	b.WriteString(v[last:])
	return b.String()
}

// declarationEnd returns where the value that starts at from ends: at the ; or } that closes the declaration. It is -1 when a
// { comes first: what looked like a declaration ("a:hover") was the selector of a rule.
func declarationEnd(s string, from int) int {
	depth := 0
	for i := from; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			if depth--; depth < 0 {
				return i
			}
		case ';', '}':
			if depth == 0 {
				return i
			}
		case '{':
			if depth == 0 {
				return -1
			}
		case '"', '\'':
			i = skipString(s, i) - 1
		case '/':
			if i+1 < len(s) && s[i+1] == '*' {
				i = skipComment(s, i) - 1
			}
		}
	}
	return len(s)
}

// css changes the colours in the declarations of a style sheet or of a style attribute. A declaration starts after a {, a ;
// or a } (or at the start of the text); anything else (selectors, the conditions of @media, what is inside a value) is only
// copied.
func (d *darker) css(s string) string {
	var b strings.Builder
	last := 0
	prev := byte(';') // the last thing that was not white space or a comment
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case isSpace(c):
			i++
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			i = skipComment(s, i)
		case c == '"' || c == '\'':
			i, prev = skipString(s, i), c
		case c == '{' || c == ';' || c == '}':
			i, prev = i+1, c
		case isIdentStart(s, i):
			j := i
			for j < len(s) && isIdentChar(s[j]) {
				j++
			}
			k := j
			for k < len(s) && isSpace(s[k]) {
				k++
			}
			if prev == '{' || prev == ';' || prev == '}' {
				if t, ok := propTone[strings.ToLower(s[i:j])]; ok && k < len(s) && s[k] == ':' {
					if end := declarationEnd(s, k+1); end >= 0 {
						b.WriteString(s[last : k+1])
						b.WriteString(d.value(s[k+1:end], t))
						last, i, prev = end, end, ':'
						continue
					}
				}
			}
			i, prev = j, 'a'
		default:
			i, prev = i+1, c
		}
	}
	b.WriteString(s[last:])
	return b.String()
}

// attribute changes a colour in an attribute of old HTML (see attrTone). It returns the value unchanged when the attribute
// is no colour that can be read.
func (d *darker) attribute(tag, name, val string) string {
	t, ok := attrTone(tag, name)
	if !ok {
		return val
	}
	c, ok := legacyColour(val)
	if !ok {
		return val
	}
	return darkColour(c, t).css()
}

// ---- the document ----

// The colours a dark document starts from, which are those that the colours of a mail are changed to: what was white is the
// page, what was black is the text, and a link is the colour of the links of a mail, made fit to read.
var (
	darkPage = pageColour.css()
	darkInk  = darkText(colour{0, 0, 0, 1}).css()
	darkLink = darkText(colour{0x05 / 255.0, 0x63 / 255.0, 0xc1 / 255.0, 1}).css()
)
