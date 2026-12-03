package mailhtml

import "strings"

// tokenKind is what a token of the HTML text is.
type tokenKind int

const (
	tokText    tokenKind = iota // text between tags, with its character references as written
	tokStart                    // <name attributes>
	tokEnd                      // </name>
	tokComment                  // <!-- ... -->, <!doctype ...>, <? ... ?>, <![if ...]>, and a tag the text ends in: nothing a browser shows
	tokRaw                      // the text of a script or style element, up to its end tag
)

// attr is one attribute of a tag. The name is lower case; the value is as written, without its quotes.
type attr struct {
	name   string
	val    string
	hasVal bool
}

// token is one piece of the HTML text.
type token struct {
	kind  tokenKind
	raw   string // the text of the token as it is in the source
	name  string // the lower case tag name of a start or end tag, and the element of a tokRaw
	attrs []attr
}

// lexer cuts HTML into tokens the way the HTML standard does it for the cases that matter here: where a tag ends when a
// quote is not closed, what a comment is, and that script and style hold text up to their end tag. It does not build a
// tree and it does not repair anything: what Render writes is made of these tokens, so a browser that reads the output
// reads the same tags that the lexer saw. Text that the browser would take for a tag and the lexer does not (or the
// other way round) is where a sanitizer breaks, so the rules below follow the standard and not a regular expression.
type lexer struct {
	s string
	i int
	// rawFor is the element (script or style) whose start tag was returned last: its text is the next token.
	rawFor string
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r' }

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// startsMarkup reports whether the '<' at s[i] begins a tag, a comment or a declaration. Any other '<' is text.
func startsMarkup(s string, i int) bool {
	if i+1 >= len(s) {
		return false
	}
	c := s[i+1]
	switch {
	case isLetter(c), c == '!', c == '?':
		return true
	case c == '/':
		return i+2 < len(s) && isLetter(s[i+2])
	}
	return false
}

// next returns the next token, or false at the end of the text.
func (l *lexer) next() (token, bool) {
	s := l.s
	if l.rawFor != "" {
		name := l.rawFor
		l.rawFor = ""
		if end := rawTextEnd(s, l.i, name); end > l.i {
			t := token{kind: tokRaw, name: name, raw: s[l.i:end]}
			l.i = end
			return t, true
		}
	}
	if l.i >= len(s) {
		return token{}, false
	}
	start := l.i
	if s[start] != '<' || !startsMarkup(s, start) {
		j := start + 1
		for j < len(s) {
			k := strings.IndexByte(s[j:], '<')
			if k < 0 {
				j = len(s)
				break
			}
			j += k
			if startsMarkup(s, j) {
				break
			}
			j++
		}
		l.i = j
		return token{kind: tokText, raw: s[start:j]}, true
	}

	switch c := s[start+1]; {
	case c == '!' && strings.HasPrefix(s[start:], "<!--"):
		end := commentEnd(s, start+4)
		l.i = end
		return token{kind: tokComment, raw: s[start:end]}, true
	case c == '!' || c == '?':
		end := len(s)
		if k := strings.IndexByte(s[start:], '>'); k >= 0 {
			end = start + k + 1
		}
		l.i = end
		return token{kind: tokComment, raw: s[start:end]}, true
	}

	tok, end, ok := parseTag(s, start)
	if !ok { // the text ends inside the tag: the browser drops it, so do we
		l.i = len(s)
		return token{kind: tokComment, raw: s[start:]}, true
	}
	l.i = end
	tok.raw = s[start:end]
	if tok.kind == tokStart && (tok.name == "script" || tok.name == "style") {
		l.rawFor = tok.name
	}
	return tok, true
}

// commentEnd returns the offset after a comment whose text starts at i: the standard ends it at "-->" or "--!>", and
// "<!-->" and "<!--->" are empty comments.
func commentEnd(s string, i int) int {
	if strings.HasPrefix(s[i:], ">") {
		return i + 1
	}
	if strings.HasPrefix(s[i:], "->") {
		return i + 2
	}
	end := len(s)
	if k := strings.Index(s[i:], "-->"); k >= 0 {
		end = i + k + 3
	}
	if k := strings.Index(s[i:], "--!>"); k >= 0 && i+k+4 < end {
		end = i + k + 4
	}
	return end
}

// rawTextEnd returns the offset of the end tag of a script or style element whose text starts at i, or the end of the
// source when there is none. The end tag itself is left for the lexer to read as a token. It looks for the end tag
// without making a lower case copy of the rest of the text, so that many elements cost no more than one.
func rawTextEnd(s string, i int, name string) int {
	tag := "</" + name
	for j := i; j < len(s); {
		k := strings.IndexByte(s[j:], '<')
		if k < 0 {
			return len(s)
		}
		j += k
		if j+len(tag) <= len(s) && strings.EqualFold(s[j:j+len(tag)], tag) {
			at := j + len(tag)
			if at >= len(s) || isSpace(s[at]) || s[at] == '/' || s[at] == '>' {
				return j
			}
		}
		j++
	}
	return len(s)
}

// parseTag reads a start or end tag at s[i]. ok is false when the text ends inside the tag.
func parseTag(s string, i int) (tok token, end int, ok bool) {
	j := i + 1
	kind := tokStart
	if s[j] == '/' {
		kind = tokEnd
		j++
	}
	n := j
	for n < len(s) && !isSpace(s[n]) && s[n] != '/' && s[n] != '>' {
		n++
	}
	tok = token{kind: kind, name: strings.ToLower(s[j:n])}
	j = n
	for {
		for j < len(s) && (isSpace(s[j]) || s[j] == '/') {
			j++
		}
		if j >= len(s) {
			return token{}, len(s), false
		}
		if s[j] == '>' {
			return tok, j + 1, true
		}
		// the name of an attribute: a leading '=' belongs to it
		n = j
		if s[n] == '=' {
			n++
		}
		for n < len(s) && !isSpace(s[n]) && s[n] != '/' && s[n] != '>' && s[n] != '=' {
			n++
		}
		a := attr{name: strings.ToLower(s[j:n])}
		j = n
		for j < len(s) && isSpace(s[j]) {
			j++
		}
		if j < len(s) && s[j] == '=' {
			j++
			for j < len(s) && isSpace(s[j]) {
				j++
			}
			if j >= len(s) {
				return token{}, len(s), false
			}
			a.hasVal = true
			switch q := s[j]; q {
			case '"', '\'':
				k := strings.IndexByte(s[j+1:], q)
				if k < 0 {
					return token{}, len(s), false
				}
				a.val = s[j+1 : j+1+k]
				j += k + 2
			default:
				n = j
				for n < len(s) && !isSpace(s[n]) && s[n] != '>' {
					n++
				}
				a.val = s[j:n]
				j = n
			}
		}
		if kind == tokStart {
			tok.attrs = append(tok.attrs, a)
		}
	}
}
