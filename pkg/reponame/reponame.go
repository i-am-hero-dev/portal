// Package reponame is the one check for a GitHub repository name that is
// put in a path or a URL. The pattern alone lets "." and ".." through, which
// climb out of a folder or a URL route, so the check refuses them
// explicitly; every place that takes an owner/name from outside uses it.
package reponame

import (
	"regexp"
	"strings"
)

// partRe is one owner or repo name: letters, digits, "_", "." and "-".
var partRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

// ValidPart reports whether s is a safe owner or repo name: the pattern, and
// not a path step ("." or "..").
func ValidPart(s string) bool {
	return s != "." && s != ".." && partRe.MatchString(s)
}

// Valid reports whether s is exactly owner/name with both parts valid.
func Valid(s string) bool {
	owner, name, ok := strings.Cut(s, "/")
	return ok && ValidPart(owner) && ValidPart(name)
}
