package tasktier

import "regexp"

const keyWholeDiff = "whole_diff"

// namePattern is what a tier name may look like: lowercase, digits, "_" and
// "-", starting with a letter or digit, at most 32 characters.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ValidName reports whether a tier may have this name.
func ValidName(name string) bool { return namePattern.MatchString(name) && name != Unknown }

// pos remembers where in the text each part of a tier was written, so an
// issue can name the line. A nil *pos (a set edited in a form) gives line 0.
type pos struct {
	name       int
	paths      []int
	wholeDiff  int
	unmatched  int
	tests      int
	testsCover int
	reactions  []reactionPos
	checks     []int
}

// Validate checks a set that did not come from a text: duplicate or badly
// formed names, bad globs, bad reactions, an empty set. Issues carry no line.
func Validate(s Set) []Issue { return check(s, nil) }

// check is the one rule list for every source. lines[i] is the position of
// tier i when known.
func check(s Set, lines []pos) []Issue {
	var out []Issue
	if len(s) == 0 {
		return []Issue{{Key: keyTiers, Message: "a set needs at least one tier"}}
	}
	seen := map[string]bool{}
	for i, t := range s {
		var p pos
		if i < len(lines) {
			p = lines[i]
		}
		switch {
		case !namePattern.MatchString(t.Name):
			out = append(out, Issue{Line: p.name, Key: "name", Message: `"` + t.Name + `" is not a valid name (a-z, 0-9, _ and -, at most 32 characters, starting with a letter or digit)`})
		case t.Name == Unknown:
			// The list filters use this word for "tier not known for gating";
			// a tier of that name could not be told apart from it.
			out = append(out, Issue{Line: p.name, Key: "name", Message: `"` + Unknown + `" is reserved: the list filters use it for tasks whose tier is not known`})
		case seen[t.Name]:
			out = append(out, Issue{Line: p.name, Key: "name", Message: `duplicate tier name "` + t.Name + `"`})
		}
		seen[t.Name] = true
		for j, g := range t.Paths {
			if msg := ValidateGlob(g); msg != "" {
				line := p.name
				if j < len(p.paths) {
					line = p.paths[j]
				}
				out = append(out, Issue{Line: line, Key: "paths", Message: msg})
			}
		}
		if t.WholeDiff && len(t.Paths) == 0 {
			out = append(out, Issue{Line: p.wholeDiff, Key: keyWholeDiff, Message: "needs paths: without them no diff has this tier"})
		}
		if msg := validateTests(t.Tests); msg != "" {
			out = append(out, Issue{Line: p.tests, Key: keyTests, Message: msg})
		}
		out = append(out, checkReactions(t.Reactions, p)...)
		out = append(out, checkChecks(t.Checks, p)...)
	}
	return append(append(out, checkCover(s, lines)...), checkUnmatched(s, lines)...)
}
