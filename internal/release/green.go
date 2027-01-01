package release

import (
	"slices"

	"iamhero.dev/internal/release/model"
)

// PullHeads says for each commit that a merged pull request made which commit was
// the last of that pull request, when the project takes the checks from there. A
// commit that is not in it is judged by its own checks: it was pushed straight to
// the branch, or two records do not agree on the head.
func PullHeads(l *model.Line, merges []Merge) map[string]string {
	if l.ChecksFrom != model.ChecksFromPull {
		return nil
	}
	heads := map[string]string{}
	for i := range merges {
		m := &merges[i]
		if have, known := heads[m.SHA]; known && have != m.Head {
			heads[m.SHA] = ""
			continue
		}
		heads[m.SHA] = m.Head
	}
	return heads
}

// greens says which commits have what the project requires of its checks.
type greens struct {
	// self is why a commit itself is not green, "" when it is.
	self []string
	// lacks is the position of the commit whose checks a release of each commit
	// waits for, -1 for none.
	lacks []int
}

// newGreens judges the checks of all commits. A green run on the branch covers
// all that the commit is built on, so there only its own checks count. The checks of a
// pull request say nothing about what lies below it on the branch, so with them
// the commits below have to be green too.
func newGreens(f *Facts) *greens {
	n := len(f.Line.Commits)
	g := &greens{self: make([]string, n), lacks: make([]int, n)}
	heads, pos := PullHeads(f.Line, f.Merges), f.Line.Positions()
	below := make([]int, n) // lacks, for a release that has the commit under others
	for i := range f.Line.Commits {
		c := &f.Line.Commits[i]
		under := -1
		if len(c.Parents) > 0 {
			if p, on := pos[c.Parents[0]]; on {
				under = below[p]
			}
		}
		switch g.self[i] = notGreen(f, c, heads[c.SHA]); {
		case c.ChecksOf == "" && notGreen(f, c, "") == "": // on the branch itself, wherever the project looks first
			g.self[i], g.lacks[i] = "", -1
		case g.self[i] == "":
			g.lacks[i] = under
		default:
			g.lacks[i] = i
		}
		below[i] = g.lacks[i]
		if below[i] == i && c.ShipsNothing() {
			below[i] = under // it needs no checks to lie under others
		}
	}
	return g
}

// AllGreen reports whether every named check is there and succeeded.
func AllGreen(names []string, have []model.Check) bool {
	return len(names) > 0 && !slices.ContainsFunc(names, func(name string) bool { return checkState(have, name) != "" })
}
