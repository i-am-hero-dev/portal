package codelimits

import (
	"bytes"
	"go/scanner"
	"go/token"
	"path"
	"strings"
)

// commentLines returns the text of the comments of a file by line number.
func commentLines(file string, src []byte) map[int]string {
	out := map[int]string{}
	add := func(no int, text string) {
		for i, l := range strings.Split(text, "\n") {
			out[no+i] += " " + l
		}
	}
	if path.Ext(file) == ".go" {
		fset := token.NewFileSet()
		f := fset.AddFile(file, -1, len(src))
		var s scanner.Scanner
		s.Init(f, src, nil, scanner.ScanComments)
		for {
			pos, tok, lit := s.Scan()
			if tok == token.EOF {
				return out
			}
			if tok == token.COMMENT {
				add(f.PositionFor(pos, false).Line, lit) // not where a //line says
			}
		}
	}
	l := &lexer{src: src}
	l.comment = func(from, to int) { add(1+bytes.Count(src[:from], []byte("\n")), string(src[from:to])) }
	switch path.Ext(file) {
	case ".js":
		l.program(false)
	case ".css":
		l.css(0)
	case ".templ":
		l.templ()
	}
	return out
}

// lexer walks over JS, CSS or templ and knows of them only what it needs to tell a
// comment from a text that looks like one.
type lexer struct {
	src     []byte
	at      int
	comment func(from, to int)
	module  bool // whether a word was read that only a module has
}

func (l *lexer) more() bool { return l.at < len(l.src) }

func (l *lexer) has(s string) bool { return bytes.HasPrefix(l.src[l.at:], []byte(s)) }

// upTo moves behind the next s, or to the end.
func (l *lexer) upTo(s string) {
	if i := bytes.Index(l.src[l.at:], []byte(s)); i >= 0 {
		l.at += i + len(s)
		return
	}
	l.at = len(l.src)
}

// slashes takes a comment of the C family that starts here.
func (l *lexer) slashes() bool {
	from := l.at
	switch {
	case l.has("//"):
		if i := bytes.IndexByte(l.src[l.at:], '\n'); i >= 0 {
			l.at += i
		} else {
			l.at = len(l.src)
		}
	case l.has("/*"):
		l.block("*/")
		return true
	default:
		return false
	}
	l.comment(from, l.at)
	return true
}

// block takes a comment that ends with end; its start is two characters or more.
func (l *lexer) block(end string) {
	from := l.at
	l.at += 2
	l.upTo(end)
	l.comment(from, l.at)
}

// quoted steps over a text in quotes. One in single or double quotes ends with its line,
// so an apostrophe in prose costs no more than that.
func (l *lexer) quoted(escapes bool) {
	q := l.src[l.at]
	for l.at++; l.more(); l.at++ {
		switch c := l.src[l.at]; {
		case c == '\\' && escapes:
			if l.at++; l.has("\r\n") {
				l.at++
			}
		case c == q:
			l.at++
			return
		case c == '\n' && q != '`':
			return
		}
	}
	l.at = len(l.src)
}

// css reads up to the bracket that closes an open one, or to the end when end is 0.
func (l *lexer) css(end byte) {
	for l.more() {
		c := l.src[l.at]
		switch {
		case l.has("/*"):
			l.block("*/")
		case l.has("<!--"): // no part of the name behind it
			l.at += 4
		case c == '"' || c == '\'':
			l.at += len(cssText.Find(l.src[l.at:]))
		case c == '\\' || c == '@' || c == '#' || c == '-' || word(c):
			from := l.at
			l.name()
			l.at = max(l.at, from+1) // a sign that begins no name
		case c == '{':
			l.at++
			l.css('}')
		case c == end && end != 0:
			l.at++
			return
		default:
			l.at++
		}
	}
}
