package tasktier

import (
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// ValidateGlob reports why pattern is not a usable path glob, "" when it is.
// Syntax is doublestar: "**" matches any number of directories (also none,
// so "**/migrations/**" hits "migrations/2.sql" at the root), "*" stays inside
// one directory, "{a,b}" alternates. Matching is case-sensitive and paths are
// relative to the repo root, so a leading "/" is refused rather than guessed.
func ValidateGlob(pattern string) string {
	switch {
	case strings.TrimSpace(pattern) == "":
		return "empty path pattern"
	case strings.HasPrefix(pattern, "/"):
		return "path pattern must be relative to the repo root, without a leading /"
	case !doublestar.ValidatePattern(pattern):
		return "bad glob " + `"` + pattern + `"`
	}
	return ""
}

// Matches returns the names of every tier of the set with a path rule that
// matches the file. Tiers may overlap, so a file can hit several. Tiers with
// no paths never match by path.
func (s Set) Matches(file string) []string {
	var hit []string
	for _, t := range s {
		for _, p := range t.Paths {
			if ok, err := doublestar.Match(p, file); err == nil && ok {
				hit = append(hit, t.Name)
				break
			}
		}
	}
	return hit
}
