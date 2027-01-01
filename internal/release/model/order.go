package model

// Arrange puts the commits after base in order, parents before children, and
// marks those of head's first-parent line that contain base. In that order the
// commits up to an OnBranch one are exactly that commit and what it is built on.
// GitHub's own order goes by date and does not promise it.
//
// Base may have come in by any parent of a merge. The first-parent commits
// before that merge do not contain it: to ship one would take base off
// production.
//
// ok is false when head is not built on base.
func Arrange(commits []Commit, base, head string) (out []Commit, ok bool) {
	if base == head {
		return nil, true
	}
	bySHA := make(map[string]*Commit, len(commits))
	for i := range commits {
		bySHA[commits[i].SHA] = &commits[i]
	}
	order := make([]*Commit, 0, len(commits))
	seen := map[string]bool{}
	hasBase := map[string]bool{base: true}
	var visit func(sha string)
	visit = func(sha string) {
		c := bySHA[sha]
		if c == nil || seen[sha] {
			return // on production already, or placed
		}
		seen[sha] = true
		for _, p := range c.Parents {
			visit(p)
			if hasBase[p] {
				hasBase[sha] = true
			}
		}
		order = append(order, c)
	}
	visit(head)
	if !hasBase[head] {
		return nil, false
	}
	// !c.OnBranch ends the walk should a broken answer hold a cycle.
	for c := bySHA[head]; c != nil && !c.OnBranch && c.SHA != base && hasBase[c.SHA]; c = bySHA[c.Parents[0]] {
		c.OnBranch = true
	}
	out = make([]Commit, 0, len(order))
	for _, c := range order {
		out = append(out, *c)
	}
	return out, true
}

// Positions says where each commit is.
func (l *Line) Positions() map[string]int {
	pos := make(map[string]int, len(l.Commits))
	for i := range l.Commits {
		pos[l.Commits[i].SHA] = i
	}
	return pos
}

// Ancestors are the positions of the commit at i and of all it is built on.
// pos is Positions.
func (l *Line) Ancestors(pos map[string]int, i int) []int {
	out := []int{i}
	seen := make([]bool, len(l.Commits))
	seen[i] = true
	for k := 0; k < len(out); k++ {
		for _, p := range l.Commits[out[k]].Parents {
			if j, have := pos[p]; have && !seen[j] {
				seen[j] = true
				out = append(out, j)
			}
		}
	}
	return out
}
