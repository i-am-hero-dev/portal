package vaultlink

import (
	"errors"
	"regexp"
	"strings"
)

// RefScheme starts a vault link stored on a task: vault:<vault>/<path>.
const RefScheme = "vault:"

// nameRe: a vault name appears in links, so it is letters, digits, _ and -.
var nameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ErrBadRef: the text is not vault:<vault>/<allowed path>.
var ErrBadRef = errors.New("vault link must look like vault:<vault>/<path>, e.g. vault:notes/projects/x.md")

// ValidName reports whether name may name a vault.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// IsRef reports whether s starts with the vault: scheme (any case).
func IsRef(s string) bool {
	s = strings.TrimSpace(s)
	return len(s) >= len(RefScheme) && strings.EqualFold(s[:len(RefScheme)], RefScheme)
}

// ParseRef splits vault:<vault>/<path> and checks both parts (CleanPath).
func ParseRef(ref string) (name, path string, err error) {
	if !IsRef(ref) {
		return "", "", ErrBadRef
	}
	rest := strings.TrimSpace(ref)[len(RefScheme):]
	name, path, ok := strings.Cut(rest, "/")
	if !ok || !ValidName(name) {
		return "", "", ErrBadRef
	}
	if _, err := CleanPath(path); err != nil {
		return "", "", err
	}
	return name, path, nil
}
