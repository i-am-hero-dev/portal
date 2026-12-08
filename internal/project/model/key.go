package model

import (
	"regexp"
	"strings"
)

// nonAlphaRegex matches any non-letter character for key generation.
var nonAlphaRegex = regexp.MustCompile(`[^A-Z]`)

// GenerateKey creates a short uppercase project key from a project name.
// It takes the first word (or first 4 characters of the name), uppercases it,
// strips non-alpha characters, and truncates to 10 characters max.
// Examples: "My Hero Project" -> "MY", "iamhero.dev" -> "IAMH", "hero" -> "HERO".
func GenerateKey(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "PROJ"
	}

	// Use first word if multi-word name.
	parts := strings.Fields(name)
	candidate := parts[0]
	if len(candidate) < 3 && len(parts) > 1 {
		// If first word is too short (e.g. "My"), use first two words.
		candidate = parts[0] + parts[1]
	}

	key := strings.ToUpper(candidate)
	key = nonAlphaRegex.ReplaceAllString(key, "")

	if len(key) > 10 {
		key = key[:10]
	}
	if key == "" {
		return "PROJ"
	}
	return key
}
