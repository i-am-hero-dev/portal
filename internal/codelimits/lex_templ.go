package codelimits

import (
	"bytes"
	"regexp"
)

// templ reads a templ file: Go code with templates, stylesheets and scripts between.
func (l *lexer) templ() {
	for l.more() {
		if l.at == 0 || l.src[l.at-1] == '\n' {
			var body func()
			switch {
			case l.has("templ "):
				body = l.markup
			case l.has("css "):
				body = func() { l.css('}') }
			case l.has("script "):
				body = func() { l.js('}', place{}) }
			}
			if body != nil {
				l.golang('{', false)
				body()
				continue
			}
		}
		l.goStep()
	}
}

// goStep steps over one comment, text or character of Go code.
func (l *lexer) goStep() {
	switch c := l.src[l.at]; {
	case l.slashes():
	case c == '"' || c == '\'':
		l.quoted(true)
	case c == '`':
		l.quoted(false)
	default:
		l.at++
	}
}

// golang reads Go code up to end outside of brackets. With line it also stops at the end
// of a line or of the block there, and takes { for the end only when it is the last sign
// of its line: else it belongs to a value. It says whether it stopped at end.
func (l *lexer) golang(end byte, line bool) bool {
	depth, call := 0, line && l.src[l.at] == '@'
	for l.more() {
		c := l.src[l.at]
		switch {
		case depth == 0 && c == end && (!line || lastOfLine.Match(l.src[l.at+1:])):
			l.at++
			return true
		case depth == 0 && line && (c == '\n' || c == '}'):
			return false
		case depth == 0 && call && (c == '<' || c == ' ' && !bytes.HasPrefix(bytes.TrimLeft(l.src[l.at:], " "), []byte("{"))):
			return false // prose or an element follows
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		}
		l.goStep()
	}
	return false
}

var (
	lastOfLine = regexp.MustCompile(`^[ \t\r]*(\n|//|/\*)`)
	statement  = regexp.MustCompile(`^(@|(if|for|switch|case|else)[ \t]|default:)`)
	closing    = map[bool]*regexp.Regexp{true: regexp.MustCompile(`(?i)</script`), false: regexp.MustCompile(`(?i)</style`)}
	typeModule = regexp.MustCompile(`(?i)\stype\s*=\s*["']?module\b`)
	element    = regexp.MustCompile(`^<(?i:(script)|style)[\s>]`)
)

// markup reads the inside of a template up to the bracket that closes it. Only where a
// new part begins, not in the middle of prose, // is a comment and a word such as if is code.
func (l *lexer) markup() {
	begins := true
	for l.more() {
		c := l.src[l.at]
		switch {
		case c == '}':
			l.at++
			return
		case l.has("<!--"):
			l.block("-->")
			begins = true
		case c == '<':
			l.tag()
			begins = true
		case c == '{':
			l.at++
			l.golang('}', false)
			begins = true
		case begins && l.slashes():
		case begins && statement.Match(l.src[l.at:]):
			for l.golang('{', true) {
				l.markup()
				for l.more() && (l.src[l.at] == ' ' || l.src[l.at] == '\t') {
					l.at++
				}
				if !l.has("else") {
					break
				}
			}
		default:
			begins = c == '\n' || begins && (c == ' ' || c == '\t' || c == '\r')
			l.at++
		}
	}
}

// tag reads <…> with its attributes, and the whole of a script or style element.
func (l *lexer) tag() {
	inside, from := element.FindSubmatch(l.src[l.at:]), l.at
	for l.at++; l.more() && l.src[l.at] != '>'; {
		c, before := l.src[l.at], l.src[l.at-1]
		switch {
		case c == '"' || c == '\'':
			// Unlike a text of Go it may go over lines.
			l.at++
			l.upTo(string(c))
		case c == '{':
			l.at++
			l.golang('}', false)
		case (before == ' ' || before == '\t' || before == '\n') && l.slashes():
		default:
			l.at++
		}
	}
	l.at = min(l.at+1, len(l.src))
	if inside == nil {
		return
	}
	script, isModule := inside[1] != nil, typeModule.Match(l.src[from:l.at])
	to := len(l.src) - l.at
	if at := closing[script].FindIndex(l.src[l.at:]); at != nil {
		to = at[0]
	}
	in := &lexer{src: l.src[:l.at+to], at: l.at, comment: l.comment}
	if script {
		in.program(isModule)
	} else {
		in.css(0)
	}
	l.at += to
}
