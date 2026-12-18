package model

import (
	"fmt"
	"regexp"
	"strings"
)

// nonAlphaRegex matches any non-letter character for key generation.
var nonAlphaRegex = regexp.MustCompile(`[^A-Z]`)

// MaxKeySuffix is the highest number appended to a taken key (HERO2 to
// HERO100). The project service tries 2 to 10; the key migration went to 100.
const MaxKeySuffix = 100

// KeyLastResortSuffix is the migration's last resort when even HERO100 is
// taken: the base key plus this letter.
const KeyLastResortSuffix = "X"

// KeyCandidates lists every key a project can end up with from one base key:
// the base, the numbered ones (base2 to base100) and the last resort (baseX).
// pkg/taskkey's tests run all of them through its key patterns, so the
// patterns cannot drift from what generation produces.
func KeyCandidates(base string) []string {
	out := []string{base}
	for i := 2; i <= MaxKeySuffix; i++ {
		out = append(out, fmt.Sprintf("%s%d", base, i))
	}
	return append(out, base+KeyLastResortSuffix)
}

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
