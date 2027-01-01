package release

import (
	"slices"

	"iamhero.dev/internal/release/model"
)

// A commit with code that names no task is judged alone, by the verdicts that
// name it, whichever task they were given on: the newest one that counts decides.
// Such an ok says nothing about other commits of its task. It counts only when it
// is of a Codex session that iamhero knows: nothing says who wrote the commit, so
// any Claude session could be the author.

// findAlone notes the commits that name no task and need a review.
func (r *reviews) findAlone() {
	for i := range r.tasks {
		if len(r.tasks[i]) == 0 && !r.needsNoReview(i) {
			r.alone[i] = ""
		}
	}
}

func (r *reviews) isAlone(i int) bool {
	_, ok := r.alone[i]
	return ok
}

// placeAlone gives the commits without a task their verdicts. One that was sent
// back is also accepted by an ok on the same task at a later commit of that task,
// its fix. An ok of another commit without a task is about that one only.
func (r *reviews) placeAlone(verdicts []Verdict, pos map[string]int, mergeOf map[int][]Merge) {
	for k := range verdicts {
		v := &verdicts[k]
		i := r.find(v.SHA)
		if i < 0 && v.OK {
			i = r.headAt(v, mergeOf)
		}
		if i < 0 {
			continue
		}
		if v.OK && v.Codex && !v.Unknown {
			for _, at := range r.ancestors(pos, i) {
				if !r.isAlone(at) {
					continue
				}
				if at == i || (slices.Contains(r.tasks[i], v.TaskKey) && r.sentBack(verdicts, at, v)) {
					r.addAlone(at, cover{Verdict: v, pos: i})
				}
			}
			continue
		}
		switch {
		case !r.isAlone(i):
		case !v.OK:
			r.addAlone(i, cover{Verdict: v, pos: i})
		case v.Unknown:
			r.alone[i] = unknownReviewer(v.TaskKey)
		default:
			r.alone[i] = "the ok of " + v.TaskKey + " does not count, it is not of a Codex session"
		}
	}
	for i := range r.alone {
		if v := r.newestAlone(i, len(r.tasks)); v != nil {
			r.tasks[i] = []string{v.TaskKey}
		}
	}
}

func (r *reviews) addAlone(i int, c cover) {
	if r.isAlone(i) {
		r.covers[i] = append(r.covers[i], c)
	}
}

// sentBack reports whether the newest "back" before ok that names the commit at i
// was given on the task of ok.
func (r *reviews) sentBack(verdicts []Verdict, i int, ok *Verdict) bool {
	var back *Verdict
	for k := range verdicts {
		if v := &verdicts[k]; !v.OK && v.At.Before(ok.At) && r.find(v.SHA) == i && (back == nil || v.At.After(back.At)) {
			back = v
		}
	}
	return back != nil && back.TaskKey == ok.TaskKey
}

// newestAlone is the verdict that decides about the commit at i in a release of j.
func (r *reviews) newestAlone(i, j int) *Verdict {
	return r.newestAloneOf(i, j, func(*cover) bool { return true })
}

// newestAloneOf is newestAlone as if only these verdicts were given.
func (r *reviews) newestAloneOf(i, j int, given func(*cover) bool) *Verdict {
	var out *Verdict
	for k := range r.covers[i] {
		c := &r.covers[i][k]
		if given(c) && (!c.OK || c.pos <= j) && (out == nil || !c.At.Before(out.At)) {
			out = c.Verdict
		}
	}
	return out
}

// placeOnly gives the verdict to its commit and to none that it is built on: it says
// nothing about the other work of the task, whose back it does not answer either.
func (r *reviews) placeOnly(v *Verdict, mergeOf map[int][]Merge) {
	if i := r.find(v.SHA); i >= 0 && slices.Contains(r.tasks[i], v.TaskKey) {
		r.covers[i] = append(r.covers[i], cover{Verdict: v, pos: i})
	}
	if !v.OK {
		r.backs[v.TaskKey] = append(r.backs[v.TaskKey], refusal{Verdict: v, pos: r.positionOf(v, mergeOf)})
	}
}

// onlyAlone reports whether a verdict speaks for a commit without a task and for
// no other: an ok on it, and a "back" that a later ok on it of the same task
// answered. Any other "back" also holds its task, as every one does.
func (r *reviews) onlyAlone(v *Verdict) bool {
	i := r.find(v.SHA)
	if !r.isAlone(i) {
		return false
	}
	if v.CommitOnly {
		return true
	}
	if v.OK {
		r.elsewhere[v.TaskKey] = true
		return true
	}
	return slices.ContainsFunc(r.covers[i], func(c cover) bool {
		return c.OK && c.pos == i && c.TaskKey == v.TaskKey && c.At.After(v.At)
	})
}

func (r *reviews) blockAlone(i, j int) *Block {
	c, v := &r.line.Commits[i], r.newestAlone(i, j)
	switch {
	case v != nil && !v.OK && (!r.inForce(i, j) || !r.approvals[i].At.After(v.At)) && !r.stands("", i, j):
		return &Block{Reason: ReasonBack, Alone: true, Detail: "the newest review of this commit, on " + v.TaskKey + ", sent it back. An ok of a Codex session on a later commit of " + v.TaskKey + " that fixes it, or the approval of the owner, lets it ship" + r.saysEnded(i, j)}
	case v != nil || r.approvals[i] != nil || r.needsNoReview(i):
		return nil
	}
	return &Block{Reason: ReasonNoTask, Alone: true, Detail: noTask(c, r.alone[i])}
}

// noTask says why the commit is held; void is why an ok on it does not count.
func noTask(c *model.Commit, void string) string {
	why := "the commit names no task of the project and changes more than texts"
	switch {
	case c.MergeRead:
		why = "the merge names no task of the project, and it may have changes of its own, such as a resolved conflict"
	case len(c.Parents) > 1:
		why = "the merge names no task of the project, and it is not compared with its parents yet: that is tried at the next read, within the hour"
	case !c.FilesRead:
		why = "the commit names no task of the project, and its files are not read yet: that is tried at the next read, within the hour"
	}
	if void != "" {
		return why + "; " + void
	}
	return why
}
