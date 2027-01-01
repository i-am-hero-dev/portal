package modelread

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// ownRe is what stands before a text of Ruby or HCL and cannot stand so in a script:
	// "x = ", "x => ". callRe is "f(x, ", which in a script can stand in quotes.
	ownRe  = regexp.MustCompile(`^\s*[^\s=]+\s+(\|\||&&|\+)?=\s*$|=>\s*$`)
	callRe = regexp.MustCompile(`\w\([^()]*$`)
	// percentRe is the bracket of a text such as "%x(" or "%q(": no call, and it can hold a script.
	percentRe = regexp.MustCompile(`%[A-Za-z]\([^()]*$`)
	// bothRe is a text in quotes that ends at the same sign for Ruby, HCL and the shell.
	bothRe = regexp.MustCompile(`"([^"\\]|\\.)*"|'[^'\\]*'`)
	// hashNoteRe is the only comment that a script has.
	hashNoteRe = regexp.MustCompile(`(^|\s)#.*$`)
)

// owns says whether only the language, no script, can start a text behind before.
// unsure: it looks like a call, but a script may have the bracket in quotes, behind a
// backslash, in backticks or in "${…}".
func (l lang) owns(before string) (own, unsure bool) {
	if !l.soft {
		return false, false
	}
	if ownRe.MatchString(before) {
		return true, false
	}
	if !callRe.MatchString(before) {
		return false, false
	}
	bare := bothRe.ReplaceAllString(before, "x")
	own = callRe.MatchString(bare) && !percentRe.MatchString(bare) && !strings.ContainsAny(bare, "\"'\\") &&
		!strings.Contains(before, "`") && !strings.Contains(before, "${")
	return own, !own
}

// inCode is heredocs for a line of code. What "//" or "-- " makes a comment there is a word like
// any other in a script. When that changes what the line starts, or lets the command go on in
// the next line, nobody knows where it ends.
func (l lang) inCode(line string) []heredoc {
	short, script := withoutComment(line), upTo(hashNoteRe, line)
	docs := l.read(short, short != line)
	if script == short {
		return docs
	}
	same := func(a, b heredoc) bool { return a.op == b.op && a.word == b.word }
	if all := l.read(script, script != line); len(all) > 0 && (all[0].endless || !slices.EqualFunc(docs, all, same)) {
		all[0].endless = true
		return all
	}
	return docs
}
