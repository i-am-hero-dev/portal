package tasktier

const keyUnmatched = "unmatched"

// checkUnmatched refuses a fallback that can never apply or that would lead to a second guess.
func checkUnmatched(s Set, lines []pos) []Issue {
	var out []Issue
	for i, t := range s {
		if t.Unmatched == "" {
			continue
		}
		var p pos
		if i < len(lines) {
			p = lines[i]
		}
		to, ok := s.Find(t.Unmatched)
		msg := ""
		switch {
		case len(t.Paths) == 0:
			msg = "needs paths in the same tier: without them no diff can bear the guess out"
		case !ok:
			msg = `"` + t.Unmatched + `" is not a tier of this set`
		case len(to.Paths) > 0 || to.Split || to.Unmatched != "":
			msg = `"` + t.Unmatched + `" must be a tier without paths, split and unmatched`
		}
		if msg != "" {
			out = append(out, Issue{Line: p.unmatched, Key: keyUnmatched, Message: msg})
		}
	}
	return out
}

// unmatchedFallback is the tier that stands in for a guess which the diff of v does not
// bear out. Only a full read under the set in force counts: an older one did not look
// for the paths that set has now.
func unmatchedFallback(v *Values, set Set) (string, bool) {
	a := v.Actual
	if a.StateOrPending() != StateComplete || len(a.Names) > 0 {
		return "", false
	}
	guess, ok := set.Find(v.Predicted)
	if !ok || guess.Unmatched == "" || len(guess.Paths) == 0 || a.Version != set.Version() {
		return "", false
	}
	return guess.Unmatched, true
}
