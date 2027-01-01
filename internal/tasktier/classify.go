package tasktier

import "sort"

// Classification is what the diff says: the tiers whose path rules some
// changed file hit, and which files hit which tier.
type Classification struct {
	// Names are the tiers hit, in the order of the set.
	Names []string
	// Files maps a tier name to the changed files that hit it, sorted.
	Files map[string][]string
}

// Classify is the one classifier, a pure function of the changed files and
// the set in force: no I/O, no model. Callers read the files, so the same
// rules judge a PR before its merge and the task's commits at review.
//
// A file hits every tier whose path globs match it, so one file may belong to
// several tiers. A tier with no paths is never hit by a path: "fix" or
// "security" describe the shape of the work, which only the predictor or the
// owner can tell. So a diff that touches no path tier gives the empty set,
// and the prediction or its `unmatched` tier stands (see Resolve).
//
// A tier with WholeDiff is hit only when every changed file matches it.
//
// files must carry both names of a rename and the paths of deleted files; the
// caller lists them, and a path is relative to the repo root.
func Classify(files []string, set Set) Classification {
	c := Classification{Files: map[string][]string{}}
	seen := map[string]bool{}
	for _, f := range files {
		if seen[f] {
			continue
		}
		seen[f] = true
		for _, name := range set.Matches(f) {
			c.Files[name] = append(c.Files[name], f)
		}
	}
	for _, t := range set {
		if t.WholeDiff && len(c.Files[t.Name]) != len(seen) {
			delete(c.Files, t.Name) // some changed file is something else
		}
		if fs, ok := c.Files[t.Name]; ok {
			sort.Strings(fs)
			c.Names = append(c.Names, t.Name)
		}
	}
	return c
}
