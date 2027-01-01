package codelimits

import (
	"bytes"
	"slices"
	"strings"
)

// place says where a piece of JS stands: some words are keywords only in some places.
type place struct {
	async, gen bool   // await and yield are keywords, else they are names
	value      bool   // the inside of ( ), [ ] or ${ }
	members    bool   // the inside of an object or a class
	head       string // the word before ( when it is the one of a statement
}

// inner is a place in this one with the same functions around it.
func (p place) inner() place { return place{async: p.async, gen: p.gen} }

// script reads one level of brackets of JS. A new level is a new script.
type script struct {
	*lexer
	in, outer place  // outer is what in was before an arrow without { }
	last      string // the word or sign before; "" at the start, "text" for a value
	key       bool   // whether the name of a member comes, which is no keyword
	line      bool   // whether a new line begins since last
	choices   int    // open ? of a ? b : c
	atArrow   int    // choices at the arrow
	split     bool   // whether the of of this for was there

	async, star bool // the words before a function or method
	head        place
	function    bool // the ( ) and { } of a function come
	class       bool // the { } of a class comes
	named       bool // last ends var a, break a or import "a": on the next line a statement begins
	declaring   bool // a statement with const, let or var goes on
	isValue     bool // that function or class is a part of an expression
}

// js reads up to the bracket that closes an open one, or to the end when end is 0.
func (l *lexer) js(end byte, in place) {
	if l.at == 0 && l.has("#!") {
		l.upTo("\n")
	}
	s := &script{lexer: l, in: in, outer: in, key: in.members}
	for s.space(); l.more(); s.space() {
		if end != 0 && l.src[l.at] == end {
			l.at++
			return
		}
		if s.line && slices.Contains([]string{"return", "break", "continue", "debugger", "yield"}, s.last) {
			s.last = ";"
		}
		s.step()
		s.line = false
	}
}

// space steps over spaces and comments.
func (s *script) space() {
	for s.more() {
		from := s.at
		if !s.slashes() {
			if !bytes.ContainsRune([]byte(" \t\r\n"), rune(s.src[s.at])) {
				return
			}
			s.at++
		}
		s.line = s.line || bytes.IndexByte(s.src[from:s.at], '\n') >= 0
	}
}

// step reads one word, text, sign or pair of brackets with all in it.
func (s *script) step() {
	c := s.src[s.at]
	switch {
	case c == '"' || c == '\'':
		s.quoted(true)
		s.named = s.last == "import" || s.last == "from"
		s.last = "text"
	case c == '`':
		s.substituted()
		s.last = "text"
	case c == '/' && (s.patternNext() || s.named && s.line):
		s.pattern()
		s.last = "text"
	case word(c) || c == '#' || c == '\\':
		s.word()
	case c == '(':
		s.round()
	case c == '[':
		s.at++
		inside := s.in.inner()
		inside.value = true
		s.js(']', inside)
		s.last = "]"
	case c == '{':
		s.at++
		s.curly()
		s.async, s.star = false, false
	default:
		s.sign(c)
	}
}

func (s *script) sign(c byte) {
	s.named = false
	for _, long := range []string{"=>", "...", "++", "--", "??", "?."} {
		if !s.has(long) || long == "?." && number(s.src[s.at+2:]) {
			continue
		}
		s.at += len(long)
		switch long {
		case "++", "--": // a value before it stays one
			if s.line && s.ended() {
				s.last = s.endStatement()
			}
			return
		case "=>":
			s.arrow()
			return
		}
		s.last, s.key = long, s.key && long != "..."
		s.async, s.star = false, false
		return
	}
	s.at++
	s.last = string(c)
	switch c {
	case '*':
		s.star = true
		return
	case ';', ',':
		s.declaring = s.declaring && c == ','
		s.in, s.key = s.outer, s.in.members
	case '=':
		s.key = false
	case '?':
		s.choices++
	case ':':
		s.key = false
		if s.choices == s.atArrow {
			s.in = s.outer
		}
		if s.choices > 0 {
			s.choices--
		} else if !s.in.value && !s.in.members {
			s.last = "" // of a label or a case: a statement begins
		}
	}
	s.async, s.star = false, false
}

// arrow begins the body of x => …, which has no yield, and await only behind async.
func (s *script) arrow() {
	async := s.async && s.last != "async" // else it is the name of the parameter
	if s.last == ")" {
		async = s.head.async
	}
	s.head = place{async: async}
	s.last = "=>"
	s.atArrow = s.choices
	s.async, s.star = false, false
	s.space()
	if !s.has("{") {
		s.in.async, s.in.gen = async, false
	}
}

func (s *script) word() {
	private, from := s.src[s.at] == '#', s.at
	digits := number(s.src[s.at:])
	for s.at++; s.more(); s.at++ {
		if s.src[s.at-1] == '\\' && s.has("u{") {
			s.upTo("}")
			s.at--
		} else if c := s.src[s.at]; !word(c) && c != '\\' && (!digits || c != '.') {
			break
		}
	}
	name := string(s.src[from:s.at])
	before := s.last
	if s.line && s.ended() && name != "in" && name != "instanceof" && name != "of" {
		before = s.endStatement()
	}
	s.last = name
	s.declaring = s.declaring || declares(name) && !s.key && before != "." && before != "?."
	s.modules(name, before)
	s.named = declares(before) || s.declaring && before == "," || before == "break" || before == "continue"
	switch {
	case private || digits || strings.Contains(name, `\`) || before == "." || before == "?.": // a.in is no in
		s.last = "text"
	case s.key && (name != "async" || before == "async" || before == "*"):
		s.last = "text"
	case s.function && (before == "function" || before == "*"), before == "class" && name != "extends":
		s.last = "text" // its own name
	case name == "of":
		s.last = "text"
		if s.in.head == "for" && !s.split && s.ends(before) {
			s.last, s.split = "in", true
		}
	case name == "await" && before == "for":
		s.last = before
	case name == "await" && !s.in.async, name == "yield" && !s.in.gen:
		s.last = "text"
	case name == "async":
		s.async, s.star = true, false
		s.isValue = before != "default" && s.opensValue(before)
	case name == "function" || name == "class":
		s.function, s.class = name == "function", name == "class"
		s.async, s.star = name == "function" && before == "async", false
		if !s.async { // else the word async has it
			s.isValue = before != "default" && s.opensValue(before)
		}
	}
}

// round reads ( ) and what it means for the { or => behind it.
func (s *script) round() {
	s.at++
	inside := s.in.inner()
	inside.value = true
	if !s.function && !s.in.members && slices.Contains([]string{"if", "while", "for", "with"}, s.last) {
		inside.head = s.last
	}
	method := s.key && s.last == "async" // async() { } is the name of one
	s.js(')', inside)
	s.head = place{async: s.async && !method, gen: s.star}
	s.async, s.star = false, false
	if s.last = ")"; inside.head != "" {
		s.last = "" // a statement begins
	}
}

// curly reads the inside of { }: of an arrow, a class, a function, an object or a block.
func (s *script) curly() {
	inside, value := s.in.inner(), false
	switch {
	case s.last == "=>":
		inside = s.head
	case s.class:
		inside.members, value = true, s.isValue
		s.class = false
	case s.last == ")" && (s.function || s.in.members):
		inside, value = s.head, s.function && s.isValue
		s.function = false
	case s.opensValue(s.last):
		inside.members, value = true, true
	}
	s.js('}', inside)
	s.key = s.in.members && !value
	if s.last = "}"; value {
		s.last = "text"
	}
}
