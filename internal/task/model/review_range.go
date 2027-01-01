package model

import (
	"regexp"
	"slices"
	"strings"
)

// lineOf is the line, or range of lines, after the name of a file.
var lineOf = regexp.MustCompile(`(?::\d.*|#L\d.*)$`)

// method is a word that makes the next word an address of a request, not a file.
var method = regexp.MustCompile(`^(?:GET|HEAD|POST|PUT|PATCH|DELETE)$`)

// host is a first folder that names a host, such as example.com, not one like web.v2.
var host = regexp.MustCompile(`^[\w-]+(?:\.[\w-]+)*\.[A-Za-z]{2,}$`)

// goSelector is the end of a Go name such as internal/runner.Report or json.Marshal.
// With a line after it, one without a small letter is an ending: README.MD:2 is a file,
// net/http.URL is not.
var goSelector, smallLetter = regexp.MustCompile(`\.[A-Z]\w*$`), regexp.MustCompile(`\.[A-Z]\w*[a-z]\w*$`)

// number is a whole number or version, such as 2.0 or v0.2.2. In tool.1 it is an ending.
var number = regexp.MustCompile(`^v?\d+(?:\.\d+)+$`)

// bareFile is a name without a folder that surely names a file when a line follows it:
// one with an ending of source or data, or a file that has none by custom. Without a
// folder the ending is all there is to tell example.com:443 from store.go:12; with one,
// any ending counts (isRepoPath).
var bareFile = regexp.MustCompile(`^(?:[\w@+-]+(?:\.[\w-]+)*\.(?:go|templ|js|mjs|cjs|jsx|ts|tsx|css|scss|html|md|json|ya?ml|toml|sh|sql|proto|py|rb|rs|java|kt|swift|c|h|cpp|txt|mod|sum|puml|svg|png|lock|env|conf|ini|xml|csv)|Dockerfile|Makefile|Procfile|LICENSE)$`)

// pathChar may stand next to a path inside a longer one: then the path is not named there.
func pathChar(c byte) bool {
	return c == '/' || c == '.' || c == '_' || c == '-' || c == '@' || c == '+' ||
		'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// OutsideChange reports whether all that this back has against the work, its points above
// a nit and nits that send it back all the same, is in files that the reviewed change does not touch. files are those it touches;
// with none nothing is known. A point that names no file is never outside.
func (r *Review) OutsideChange(files []string) bool {
	if r.Verdict != ReviewBack || len(files) == 0 {
		return false
	}
	found := false
	for i := range r.Points {
		if r.Points[i].Severity == SeverityNit && !r.Points[i].hard() {
			continue
		}
		if !outside(r.Points[i].Where, files) {
			return false
		}
		found = true
	}
	return found
}

// outside reports whether where names files, and none of them is one of files. A file of
// the change counts only as a whole path: go.mod is not tools/go.mod, nor web/app.js
// web/app.jsx. A folder of the change beside another file does not count.
func outside(where string, files []string) bool {
	if slices.ContainsFunc(files, func(f string) bool { return namedWhole(where, f) }) {
		return false // also a name with a space in it
	}
	named, address := false, false
	for _, word := range strings.FieldsFunc(where, func(c rune) bool { return strings.ContainsRune(" \t\n\r,;()[]<>`'\"", c) }) {
		if address { // the word after GET is the address of the request
			address = false
			continue
		}
		if method.MatchString(word) {
			address = true
			continue
		}
		word = strings.TrimRight(word, ".:")
		name := lineOf.ReplaceAllString(word, "")
		lined := name != word
		// ./src/a.go is the root of the repo: it is not the end of pkg/src/a.go, and in
		// ./b/src/a.go b is a folder.
		name, rooted := strings.CutPrefix(name, "./")
		whole, anchored := name, rooted // anchored: whole is the path from the root, not its end
		if !rooted && (strings.HasPrefix(name, "a/") || strings.HasPrefix(name, "b/")) {
			whole, anchored = name[2:], true // the side of a git diff
		}
		if slices.ContainsFunc(files, func(f string) bool {
			return f == whole || !anchored && strings.HasSuffix(f, "/"+name)
		}) {
			return false // a file of the change, or the end of its path, such as store.go:12
		}
		if slices.ContainsFunc(files, func(f string) bool { return strings.HasPrefix(f, strings.TrimSuffix(whole, "/")+"/") }) {
			continue // a folder of the change names no other file, and does not outweigh one
		}
		named = named || isRepoPath(whole, lined) || rooted && name != ""
	}
	return named
}

// isRepoPath: name is a path in a repo, whatever its ending. A folder is enough; without
// one, a file ending and a line (lined) are needed, or "other.js" in a sentence would
// count. Addresses, absolute paths and Go names are none.
func isRepoPath(name string, lined bool) bool {
	switch {
	case name == "", strings.Contains(name, "://"), strings.HasPrefix(name, "/"), goSelector.MatchString(name) && (!lined || smallLetter.MatchString(name)):
		return false
	case !strings.Contains(name, "/"):
		return lined && bareFile.MatchString(name)
	}
	first, _, _ := strings.Cut(name, "/")
	// A first folder with a dot inside is a host (example.com/x), except a hidden one.
	if host.MatchString(first) {
		return false
	}
	// and/or, client/server, I/O, origin/main and text/html are words, not files: a path
	// needs a line, an ending, or the name of a file that has none. 1.5/2.0 and
	// release/v0.2.2 are numbers.
	last := name[strings.LastIndex(name, "/")+1:]
	return lined || strings.Contains(last, ".") && !number.MatchString(last) || bareFile.MatchString(last)
}

// namedWhole reports whether where names the path f whole, not as part of a longer one.
func namedWhole(where, f string) bool {
	for from := 0; ; {
		i := strings.Index(where[from:], f)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(f)
		// ./ before it is the root of the repo, and so the start of the path.
		rooted := start >= 2 && where[start-2:start] == "./" && (start == 2 || !pathChar(where[start-3]))
		before := start == 0 || !pathChar(where[start-1]) || rooted
		after := end == len(where) || !pathChar(where[end]) || where[end] == '.' && (end+1 == len(where) || !pathChar(where[end+1]))
		if before && after {
			return true
		}
		from = start + 1
	}
}
