package codelimits

import (
	"regexp"
	"strconv"
	"strings"
)

func word(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// program reads all of a JS file or script element. In a module await is a keyword outside
// of functions too, and only its import and export tell a module, which can stand at the
// end: so it is read once more to see them, first as a script and then as a module.
func (l *lexer) program(module bool) {
	for _, async := range []bool{false, true} {
		look := &lexer{src: l.src, at: l.at, comment: func(int, int) {}}
		look.js(0, place{async: async})
		module = module || look.module
	}
	l.js(0, place{async: module})
}

// modules notes a word that only a module has, where it can stand: a text that is read as
// code by one of the two looks is no reason. import( … ) stands in scripts too.
func (s *script) modules(name, before string) {
	if s.key || before == "." || before == "?." || name != "export" && name != "import" {
		return
	}
	next := &script{lexer: &lexer{src: s.src, at: s.at, comment: func(int, int) {}}}
	next.space()
	if name == "import" && next.has(".") {
		next.at++
		next.space()
		s.module = s.module || next.has("meta") && !s.ends(before)
		return
	}
	starts := !s.in.value && (before == "" || before == ";" || before == "}")
	declared := next.more() && (next.has("{") || next.has("*") || word(next.src[next.at]) ||
		name == "import" && (next.has("'") || next.has(`"`)))
	s.module = s.module || starts && declared
}

// endStatement is for a line that ended a statement. It returns the sign that would.
func (s *script) endStatement() string {
	s.in, s.key = s.outer, s.in.members
	s.async, s.star, s.declaring = false, false, false
	return ";"
}

// ended says whether a statement can end behind the last word or sign.
func (s *script) ended() bool { return s.ends(s.last) }

func (s *script) ends(last string) bool {
	return last == "}" || last != "" && !begins(last) && !declares(last)
}

// declares says whether a new name follows, on the next line too.
func declares(last string) bool { return last == "const" || last == "let" || last == "var" }

// opensValue says whether a { behind this word or sign begins an object and not a block.
func (s *script) opensValue(last string) bool {
	switch last {
	case "", ";": // the ; of a for stands before a value
		return s.in.value
	case "}", ")", "else", "do":
		return false
	}
	return begins(last) || declares(last)
}

func (s *script) patternNext() bool { return begins(s.last) }

// begins says whether a value begins behind this word or sign, so that a / there begins a
// pattern; else it divides. A name that looks like a keyword is a "text" by then.
func begins(last string) bool {
	switch last {
	case "", "return", "typeof", "case", "in", "instanceof", "delete", "void", "throw", "new", "else", "do", "default", "extends",
		"await", "yield", "break", "continue", "debugger":
		return true
	}
	return !word(last[0]) && last != ")" && last != "]"
}

// number says whether text begins with a digit.
func number(text []byte) bool { return len(text) > 0 && text[0] >= '0' && text[0] <= '9' }

// pattern steps over /…/, where a / in square brackets does not end it.
func (l *lexer) pattern() {
	in := false
	for l.at++; l.more(); l.at++ {
		switch l.src[l.at] {
		case '\\':
			l.at++
		case '[':
			in = true
		case ']':
			in = false
		case '\n':
			return
		case '/':
			if !in {
				l.at++
				return
			}
		}
	}
	l.at = len(l.src)
}

// substituted steps over a template text; what stands in ${ } is code.
func (s *script) substituted() {
	for s.at++; s.more(); {
		switch {
		case s.src[s.at] == '\\':
			s.at += 2
		case s.src[s.at] == '`':
			s.at++
			return
		case s.has("${"):
			s.at += 2
			inside := s.in.inner()
			inside.value = true
			s.js('}', inside)
		default:
			s.at++
		}
	}
	s.at = min(s.at, len(s.src))
}

// cssPlain is a part of a CSS name without escapes. @ and # begin other names than that of a
// function, so they are read as a part of it.
const cssPlain = `[-@#\w\x{80}-\x{10ffff}]+`

var (
	// cssEscape is a sign by its number, or any other as it stands.
	cssEscape = regexp.MustCompile(`\\(?:([0-9a-fA-F]{1,6})(?:\r\n|[ \t\r\n\f])?|([^\r\n\f]))`)
	cssPart   = regexp.MustCompile(`^(?:` + cssPlain + `|` + cssEscape.String() + `)`)
	// cssText is a text in quotes. It ends with its line, unless an escape takes the end.
	cssText = regexp.MustCompile(`^(?:"(?:[^"\\\r\n\f]|\\\r\n|\\[\r\n\f]|` + cssEscape.String() + `)*"?|'(?:[^'\\\r\n\f]|\\\r\n|\\[\r\n\f]|` + cssEscape.String() + `)*'?)`)
	// address is what stands in url( ) without quotes; one in quotes is read as a text.
	address = regexp.MustCompile(`^\([ \t\r\n\f]*(?:[^"' \t\r\n\f)\\]|\\[\s\S])(?:[^)\\]|\\[\s\S])*\)?`)
)

// name steps over a name of CSS, and over the address when the name is url.
func (l *lexer) name() {
	// The space after an escape by number belongs to it, so the name can go on behind it.
	from := l.at
	for l.more() {
		m := cssPart.Find(l.src[l.at:])
		if m == nil {
			break
		}
		l.at += len(m)
	}
	name := cssEscape.ReplaceAllStringFunc(string(l.src[from:l.at]), func(e string) string {
		m := cssEscape.FindStringSubmatch(e)
		n, err := strconv.ParseInt(m[1], 16, 32)
		if err != nil { // no number
			return m[2]
		}
		return string(rune(n))
	})
	if strings.EqualFold(name, "url") {
		l.at += len(address.Find(l.src[l.at:]))
	}
}
