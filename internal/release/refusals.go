package release

import (
	"maps"
	"slices"
	"time"
)

// refusal is a "back". Until a later ok it stops every commit of its task that
// is not only texts, but not what an earlier ok accepted before the refused work was added.
type refusal struct {
	*Verdict
	// pos is where the refused commit is on the line, -1 when it is not there.
	pos int
	// spares are the positions of such oks.
	spares map[int]bool
}

// findSpared notes for each refusal the oks it leaves in force: the refused
// commit has later work of the task that is built on the accepted one. Any other
// ok may be about the work that was refused. So is every one when the refused
// commit is not on the line. It leaves the refusals newest first.
func (r *reviews) findSpared(pos map[string]int) {
	accepted := map[string]map[int]bool{} // where each task got an ok that counts
	for i := range r.covers {
		for _, c := range r.covers[i] {
			if c.OK && !c.Void() {
				if accepted[c.TaskKey] == nil {
					accepted[c.TaskKey] = map[int]bool{}
				}
				accepted[c.TaskKey][c.pos] = true
			}
		}
	}
	for key, backs := range r.backs {
		slices.SortStableFunc(backs, func(a, b refusal) int { return b.At.Compare(a.At) })
		under := make([]map[int]bool, len(backs))
		for k := range backs {
			under[k], backs[k].spares = map[int]bool{}, map[int]bool{}
			if at := backs[k].pos; at >= 0 && len(accepted[key]) > 0 {
				for _, i := range r.ancestors(pos, at) {
					under[k][i] = true
				}
			}
		}
		for ok := range accepted[key] {
			later := r.workAfter(key, pos, ok)
			for k := range backs {
				if slices.ContainsFunc(later, func(i int) bool { return under[k][i] }) {
					backs[k].spares[ok] = true
				}
			}
		}
	}
}

// workAfter are the commits built on the one at from that name the task and are
// known to have code: a file with code was seen in them. An empty commit, one that
// is not read, and one with a cut list of texts are none. Nor is a merge: what it
// brought is in the commits it merged, and whether it has more is not certain.
func (r *reviews) workAfter(key string, pos map[string]int, from int) []int {
	var out []int
	builtOn := map[int]bool{from: true}
	for i := from + 1; i < len(r.line.Commits); i++ { // parents come first
		c := &r.line.Commits[i]
		if !slices.ContainsFunc(c.Parents, func(p string) bool { at, have := pos[p]; return have && builtOn[at] }) {
			continue
		}
		builtOn[i] = true
		if c.HasCode && len(c.Parents) == 1 && slices.Contains(r.named[i], key) {
			out = append(out, i)
		}
	}
	return out
}

// positionOf is where the reviewed commit is on the line, or the commit that the
// merge of the reviewed pull request made; -1 for neither.
func (r *reviews) positionOf(v *Verdict, mergeOf map[int][]Merge) int {
	if i := r.find(v.SHA); i >= 0 {
		return i
	}
	for _, i := range r.merged[v.TaskKey] {
		if slices.ContainsFunc(mergeOf[i], func(m Merge) bool { return m.has(v) }) {
			return i // of several merges the oldest, which leaves the fewest oks in force
		}
	}
	return -1
}

// newest is the verdict of the task that decides about the commit at i in a
// release of j: the latest "back" that no ok there answers, whichever commit it
// names, else the latest ok. An ok answers when it was given later, or when it
// accepted earlier work that the "back" is not about. The ok of a merged pull
// request answers too, see fixed.
func (r *reviews) newest(key string, i, j int) *Verdict {
	return r.newestOf(key, i, j, func(*cover) bool { return true })
}

// newestOf is newest as if only these oks were given.
func (r *reviews) newestOf(key string, i, j int, given func(*cover) bool) *Verdict {
	counts := func(c *cover) bool {
		return c.TaskKey == key && c.OK && !c.Void() && c.pos <= j && given(c)
	}
	var ok *Verdict
	for k := range r.covers[i] {
		if c := &r.covers[i][k]; counts(c) && (ok == nil || !c.At.Before(ok.At)) {
			ok = c.Verdict
		}
	}
	for k := range r.backs[key] {
		b := &r.backs[key][k]
		if ok != nil && ok.At.After(b.At) {
			break // the refusals after this one are older still
		}
		if r.fixed(b, i, j) || (b.CommitOnly && b.pos != i) {
			continue
		}
		if len(b.spares) == 0 || !slices.ContainsFunc(r.covers[i], func(c cover) bool { return counts(&c) && b.spares[c.pos] }) {
			return b.Verdict
		}
	}
	return ok
}

// stillAccepted names the newest commit whose ok is in force although the task
// was sent back, "" when there is none.
func (r *reviews) stillAccepted(back *Verdict) string {
	for _, b := range r.backs[back.TaskKey] {
		if b.Verdict != back {
			continue
		}
		for _, at := range slices.Backward(slices.Sorted(maps.Keys(b.spares))) {
			if v := r.newest(back.TaskKey, at, at); v != nil && v.OK {
				return " at " + back.SHA[:min(8, len(back.SHA))] + ", which has later work than its ok at " + r.line.Commits[at].ShortSHA() + ": that ok still counts"
			}
		}
	}
	return ""
}

// onlyNamed reports whether the back reaches the commit at i only through a pull
// request that is not its task's own: the title of the pull request names the task.
func (r *reviews) onlyNamed(v *Verdict, i int, mergeOf map[int][]Merge) bool {
	if r.find(v.SHA) >= 0 {
		return false
	}
	return !slices.ContainsFunc(mergeOf[i], func(m Merge) bool { return m.Own && m.has(v) })
}

// laterOKs is when each task got its newest ok of its own work: an ok that names a
// commit and accepts the task, not one that speaks for a single commit only.
func laterOKs(verdicts []Verdict) map[string]time.Time {
	out := map[string]time.Time{}
	for k := range verdicts {
		if v := &verdicts[k]; v.OK && !v.Void() && !v.CommitOnly && v.SHA != "" && v.At.After(out[v.TaskKey]) {
			out[v.TaskKey] = v.At
		}
	}
	return out
}

// refused reports whether a "back" of the task speaks for the commit at i, not
// only for one it is built on.
func (r *reviews) refused(key string, i int) bool {
	return slices.ContainsFunc(r.covers[i], func(c cover) bool { return c.TaskKey == key && !c.OK })
}

func unknownReviewer(key string) string {
	return "the ok of " + key + " does not count, iamhero does not know which session gave it"
}
