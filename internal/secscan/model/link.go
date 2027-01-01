package model

import (
	"net/url"
	"strconv"
	"strings"
)

// LineURL is the line in the file as the commit left it, or the commit when a part of
// the path is hidden (a secret in a file name must not go into an address).
func (f *Finding) LineURL() string {
	if strings.Contains(f.Path, "***") {
		return "https://github.com/" + EscapePath(f.Repo) + "/commit/" + url.PathEscape(f.SHA)
	}
	return "https://github.com/" + EscapePath(f.Repo) + "/blob/" + url.PathEscape(f.SHA) + "/" + EscapePath(f.Path) + "#L" + strconv.Itoa(f.Line)
}

// EscapePath escapes each part of a slash-separated path.
func EscapePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}
