package guardpaths

import (
	"errors"
	"path"
	"strings"
)

// CheckPattern says why an entry of a project's own list cannot be used. An entry
// is a file, a folder (`ansible/`) or a name with `*`, `?` or `[a-z]` in it
// (`scripts/deploy*`), always from the root of the repo.
func CheckPattern(pattern string) error {
	switch {
	case pattern == "" || pattern != strings.TrimSpace(pattern):
		return errors.New("is empty or has spaces around it")
	case strings.HasPrefix(pattern, "/"):
		return errors.New("starts with /; write it from the root of the repo without it")
	case strings.HasPrefix(pattern, "!"):
		return errors.New("starts with !; a path cannot be taken off the list")
	case strings.Contains(pattern, "**"):
		return errors.New("has **; an entry already covers everything below it")
	case path.Clean(pattern) != strings.TrimSuffix(pattern, "/") || path.Clean(pattern) == "." || strings.HasPrefix(pattern, ".."):
		return errors.New("has an empty part, . or .. in it")
	}
	if _, err := path.Match(pattern, ""); err != nil {
		return errors.New("has a [ that is not closed")
	}
	return nil
}

// matches reports whether the pattern names the cleaned path or a folder that it
// is in. A * stays within one part of the path, so `scripts/deploy*` covers
// scripts/deploy.sh and everything in scripts/deploy-tools/, not
// scripts/old/deploy.sh. Large and small letters are the same.
func matches(pattern, p string) bool {
	pattern = strings.ToLower(strings.TrimSuffix(pattern, "/"))
	depth := strings.Count(pattern, "/") + 1
	parts := strings.Split(p, "/")
	if len(parts) < depth {
		return false
	}
	ok, err := path.Match(pattern, strings.Join(parts[:depth], "/"))
	return ok || err != nil // a pattern nobody can read holds everything
}
