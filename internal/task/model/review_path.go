package model

import (
	"path"
	"regexp"
	"strings"
	"unicode"
)

// lineAfter is the line number after a file, with what may follow it: :12, :12-20, #L12, with
// a column :3:4 or as a list :3,9-12. The 2 of "a:2.go" and of "a#Logo" is none.
var lineAfter = regexp.MustCompile(`(?::L?|#L)[0-9]+(?:[-–,:]L?[0-9]+)*(?:$|[\s;:)]|[,.](?:$|\s))`)

// lineAtEnd is the same as the last thing in quotes, where a list may have spaces: :3, 9-12.
var lineAtEnd = regexp.MustCompile(`(?::L?|#L)[0-9]+(?:(?:[-–:]|,\s*)L?[0-9]+)*[\s;:).,]*$`)

// conjunction says that another place follows, and not the rest of a name. Reviewers also write
// the Ukrainian words for "and".
var conjunction = regexp.MustCompile(`^\s*(?:and|with|та|і|й|&|\+)\s`)

// separator ends a name that is not in quotes.
var separator = regexp.MustCompile(`[,;]\s`)

// fileName ends like a file does: x.go, but not v1.2 or a word.
var fileName = regexp.MustCompile(`\.[A-Za-z][A-Za-z0-9]*$`)

// laterEnd is where another name can end: after an ending like .go, or at a line number,
// whatever sign follows them.
var laterEnd = regexp.MustCompile(`\.[A-Za-z][A-Za-z0-9]*(?:$|[^A-Za-z0-9/])|(?::L?|#L)[0-9]`)

// itsLine is a line number right after a file, before a sign that lineAfter does not know.
var itsLine = regexp.MustCompile(`^(?::L?|#L)[0-9]+`)

// glued is text after a closing quote that goes on with the name: `dir/a`.go, `dir`/a.go, or
// anything up to a line number: `dir/a`(1):3, `dir/a`~:3.
var glued = regexp.MustCompile("^(?:[-/]?\\.?[\\p{L}\\p{N}_]|[^\\s`\"']*\\.[A-Za-z]|[^\\s`\"']+(?::L?|#L)[0-9])")

// pathOf is the file that the place of a finding starts with: internal/x.go of
// "internal/x.go:12, the retry". The name ends at its line number, at its closing quote, or
// at a comma or semicolon with a space. "x.go Handler" is x.go too, but only when no later
// word looks like the end of a file: "a.go copy.go" can be one name. What says less clearly
// where its file ends gives "", or words that are no file of any repo, never a shorter name.
func pathOf(where string) string {
	if where == "" {
		return ""
	}
	if end := strings.IndexByte(where[1:], where[0]); strings.IndexByte("`\"'", where[0]) >= 0 && end >= 0 {
		name, after := where[1:end+1], where[end+2:]
		if at := lineAfter.FindStringIndex(after); at != nil && at[0] == 0 {
			return cleanPath(name) // `dir/a:2 copy.go`:3, all of it is the name
		}
		if glued.MatchString(after) {
			return ""
		}
		if at := lineAtEnd.FindStringIndex(name); at != nil {
			return cleanPath(name[:at[0]])
		}
		return withoutLine(name)
	}
	name, more := where, false
	if at := separator.FindStringIndex(where); at != nil {
		name, more = where[:at[0]], true
	}
	if at := lineAfter.FindStringIndex(name); at != nil {
		// "dir/a:2 copy.go:3" can be one name, whatever is between the two numbers. Only
		// "x.go:3 and y.go:12" says that they are two.
		file, rest := name[:at[0]], name[at[1]:]
		if !(fileName.MatchString(file) && conjunction.MatchString(rest)) && laterEnd.MatchString(rest) {
			return ""
		}
		return cleanPath(file)
	}
	words := wordsOf(name)
	if len(words) == 0 || (more || len(words) > 1) && !fileName.MatchString(words[0]) {
		return ""
	}
	_, rest, _ := strings.Cut(name, words[0])
	if laterEnd.MatchString(itsLine.ReplaceAllString(rest, "")) {
		return ""
	}
	return withoutLine(words[0])
}

func wordsOf(s string) []string {
	return strings.FieldsFunc(s, func(c rune) bool { return c == ':' || unicode.IsSpace(c) })
}

// withoutLine is a name that no line number shows to be a file: a single word is none.
func withoutLine(name string) string {
	if !strings.ContainsAny(name, "./") {
		return ""
	}
	return cleanPath(name)
}

// cleanPath is a path from the root of a repo, "" when name can be none.
func cleanPath(name string) string {
	name = strings.TrimPrefix(name, "./")
	if name == "" || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "..") || strings.HasSuffix(name, "/") || path.Clean(name) != name {
		return ""
	}
	return name
}
