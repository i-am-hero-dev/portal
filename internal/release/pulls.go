package release

import (
	"slices"
	"strings"
)

// pulls.go holds what a pull request changes in the rules: whose work the commit
// of its merge is, what an ok on its last commit answers, and that a refusal of
// work that is not merged holds nothing on main.

// reviewed reports whether the verdict speaks for the commit of the merge: an ok
// at the last commit of the pull request, a "back" at any of its commits.
func (m *Merge) reviewed(v *Verdict) bool {
	if v.OK {
		return m.TaskKey == v.TaskKey && sameStart(m.Head, v.SHA)
	}
	return m.has(v)
}

// has reports whether the verdict is about a commit of the pull request.
func (m *Merge) has(v *Verdict) bool {
	return m.TaskKey == v.TaskKey && (sameStart(m.Head, v.SHA) || anyStarts(m.Commits, v.SHA))
}

func anyStarts(shas []string, sha string) bool {
	return slices.ContainsFunc(shas, func(full string) bool { return sameStart(full, sha) })
}

// sameStart reports whether the full hash starts with sha, which may be short.
func sameStart(full, sha string) bool {
	return sha != "" && strings.HasPrefix(full, strings.ToLower(sha))
}

// onlyOwn leaves the commit of a merged pull request to the task that its branch
// is named after. A title such as "fix what DEMO-5 broke (DEMO-7)" asks nothing
// of DEMO-5: its reviewers never saw this work.
func (r *reviews) onlyOwn(mergeOf map[int][]Merge) {
	for i, merges := range mergeOf {
		var own []string
		for k := range merges {
			if m := &merges[k]; m.Own && !slices.Contains(own, m.TaskKey) {
				own = append(own, m.TaskKey)
			}
		}
		if len(own) > 0 {
			slices.Sort(own)
			r.tasks[i], r.ofPull[i] = own, true
		}
	}
}

// onlyOnBranch reports whether a verdict is about work that is not on main: a
// commit of a pull request of the task that is not merged. Once it is merged the
// verdict counts for the commit of the merge.
func (r *reviews) onlyOnBranch(v *Verdict, mergeOf map[int][]Merge, unmerged []Unmerged) bool {
	return r.positionOf(v, mergeOf) < 0 && slices.ContainsFunc(unmerged, func(u Unmerged) bool {
		return u.TaskKey == v.TaskKey && anyStarts(u.Commits, v.SHA)
	})
}

// fix is an ok at the last commit of a pull request that was merged at pos.
type fix struct {
	cover
	// has are the positions of the commits the merge is built on, and its own.
	has []bool
}

// findFixes notes the oks of merged pull requests, and lets each speak for the
// refused commits of its task that the merge is built on: it is their fix. It
// does not speak for other commits before it, which its reviewer may not have
// seen.
func (r *reviews) findFixes(verdicts []Verdict, pos map[string]int, mergeOf map[int][]Merge) {
	for k := range verdicts {
		v := &verdicts[k]
		if !v.OK || v.Void() || v.CommitOnly {
			continue
		}
		at := r.headAt(v, mergeOf)
		if at < 0 {
			continue
		}
		f := fix{cover: cover{Verdict: v, pos: at}, has: r.has(pos, at)}
		r.fixes[v.TaskKey] = append(r.fixes[v.TaskKey], f)
		spoken := map[int]bool{at: true} // place did the merge itself
		for _, b := range r.backs[v.TaskKey] {
			if b.pos >= 0 && f.has[b.pos] && !spoken[b.pos] && v.At.After(b.At) && !r.isAlone(b.pos) && slices.Contains(r.tasks[b.pos], v.TaskKey) {
				spoken[b.pos] = true
				r.covers[b.pos] = append(r.covers[b.pos], f.cover)
			}
		}
	}
}

// fixed reports whether a merged pull request answers the refusal for the commit
// at i in a release of j: its ok came later, and its merge is built on both the
// refused commit, when that one is on the line, and the commit at i.
func (r *reviews) fixed(b *refusal, i, j int) bool {
	return slices.ContainsFunc(r.fixes[b.TaskKey], func(f fix) bool {
		return f.pos <= j && f.At.After(b.At) && f.has[i] && (b.pos < 0 || f.has[b.pos])
	})
}

// headAt is the position of the merge whose last commit the verdict names, -1 for
// none and for an approval of the owner. Of several it is the oldest.
func (r *reviews) headAt(v *Verdict, mergeOf map[int][]Merge) int {
	if v.Owner {
		return -1
	}
	for _, i := range r.merged[v.TaskKey] {
		if slices.ContainsFunc(mergeOf[i], func(m Merge) bool { return m.TaskKey == v.TaskKey && sameStart(m.Head, v.SHA) }) {
			return i
		}
	}
	return -1
}
