package vaultlink

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// ErrBadPath: the path may not be served (outside the vault or denied).
var ErrBadPath = errors.New("vaultlink: path is not allowed")

// denied are names never served, at any depth: secrets and Syncthing/git
// internals. A name matches exactly or, for ".env", as a prefix (.env.local).
var denied = []string{".stversions", ".stfolder", ".stignore", ".git"}

// CleanPath checks a vault-relative path: not empty, valid UTF-8, no leading
// "/", no "." or ".." segments, no empty segment, no backslash, no denied
// name. It returns the path unchanged when allowed. Spaces and non-Latin
// letters are fine. files-proxy additionally opens files through os.Root, so
// this is the first of two walls, not the only one.
func CleanPath(p string) (string, error) {
	if p == "" || !utf8.ValidString(p) || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\\\x00") {
		return "", ErrBadPath
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", ErrBadPath
		}
		// Compare the way the file system will: macOS and Windows ignore case,
		// and Windows drops trailing dots and spaces (".GIT", ".env.", ".git ").
		norm := strings.ToLower(strings.TrimRight(seg, ". "))
		if norm == "" || strings.HasPrefix(norm, ".env") {
			return "", ErrBadPath
		}
		for _, d := range denied {
			if norm == d {
				return "", ErrBadPath
			}
		}
	}
	return p, nil
}
