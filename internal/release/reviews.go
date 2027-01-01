package release

import (
	"slices"
	"time"

	"iamhero.dev/internal/release/model"
)

// reviews answers whether the commits up to a position may ship as far as
// people are concerned: verdicts, approvals and holds.
type reviews struct {
	line *model.Line
	lookups
	// tasks are the tasks of each commit.
	tasks [][]string
	// named are the tasks that each commit names itself, without those that only
	// a verdict gave it.
	named [][]string
	// covers are, for each commit, the verdicts that speak for it.
	covers    [][]cover
	holds     map[int]*model.Mark
	approvals map[int]*model.Mark
	// approved are all open approvals of each commit; approvals has the one that decides.
	approved map[int][]*model.Mark
	// unbound are the tasks with an ok that names no commit.
	unbound map[string]bool
	// backs are the refusals of each task that name a commit. One without a commit
	// is left out: it answers a review that was replaced or had ended.
	backs map[string][]refusal
	// fixes are the oks of each task at the last commit of a merged pull request.
	fixes map[string][]fix
	// ofPull are the commits that a pull request named after a task made.
	ofPull map[int]bool
	// okAt is when each task got its newest ok that names a commit.
	okAt map[string]time.Time
	// alone are the commits that name no task. The value says why an ok that
	// names the commit does not count, "" when there is none.
	alone map[int]string
	// elsewhere are the tasks with an ok that is about such a commit only.
	elsewhere map[string]bool
}

// cover is a verdict about the state at pos. It counts only for a release that
// has the commit at pos: an ok for a fix does not make the broken commit before
// it fit to ship alone.
type cover struct {
	*Verdict
	pos int
}

func emptyReviews(f *Facts) *reviews {
	return &reviews{line: f.Line, lookups: lookups{found: map[string]int{}, under: map[int][]int{}, builtOn: map[int][]bool{}}, covers: make([][]cover, len(f.Line.Commits)), holds: map[int]*model.Mark{}, approvals: map[int]*model.Mark{}, approved: map[int][]*model.Mark{}, unbound: map[string]bool{}, backs: map[string][]refusal{}, fixes: map[string][]fix{}, ofPull: map[int]bool{}, okAt: map[string]time.Time{}, alone: map[int]string{}, elsewhere: map[string]bool{}}
}

func newReviews(f *Facts) *reviews {
	r := emptyReviews(f)
	verdicts := withAccepted(f.Verdicts, f.Marks)
	mergeOf := r.name(f)
	r.refusedMerges(verdicts, mergeOf)
	r.findAlone()
	pos := f.Line.Positions()
	r.placeAlone(verdicts, pos, mergeOf)
	for k := range verdicts {
		v := &verdicts[k]
		if !v.Report.IsZero() {
			continue // about a report, never about a commit
		}
		if v.SHA == "" {
			r.unbound[v.TaskKey] = r.unbound[v.TaskKey] || v.OK
			continue
		}
		if r.onlyAlone(v) || r.onlyOnBranch(v, mergeOf, f.Unmerged) {
			continue
		}
		if v.CommitOnly {
			r.placeOnly(v, mergeOf)
			continue
		}
		r.place(v, pos, mergeOf)
		if v.OK && !v.Void() && v.At.After(r.okAt[v.TaskKey]) {
			r.okAt[v.TaskKey] = v.At
		}
		if !v.OK {
			r.backs[v.TaskKey] = append(r.backs[v.TaskKey], refusal{Verdict: v, pos: r.positionOf(v, mergeOf)})
		}
	}
	r.findFixes(verdicts, pos, mergeOf)
	r.findSpared(pos)
	for k := range f.Marks {
		m := &f.Marks[k]
		i := r.find(m.SHA)
		if i < 0 || !m.Open() {
			continue
		}
		into := r.approvals
		if m.Kind == model.KindHold {
			into = r.holds
		} else {
			r.approved[i] = append(r.approved[i], m)
		}
		if have := into[i]; have == nil || outranks(m, have) {
			into[i] = m
		}
	}
	return r
}

// place gives the verdict to the commits it speaks for: the reviewed one and
// all it is built on, or the commit that the merge of the reviewed pull request
// made.
func (r *reviews) place(v *Verdict, pos map[string]int, mergeOf map[int][]Merge) {
	if i := r.find(v.SHA); i >= 0 {
		for _, at := range r.ancestors(pos, i) {
			if r.isAlone(at) || !slices.Contains(r.tasks[at], v.TaskKey) {
				continue
			}
			r.covers[at] = append(r.covers[at], cover{Verdict: v, pos: i})
		}
	}
	if v.Owner {
		return
	}
	for _, i := range r.merged[v.TaskKey] {
		for _, m := range mergeOf[i] {
			if m.reviewed(v) {
				r.covers[i] = append(r.covers[i], cover{Verdict: v, pos: i})
			}
		}
	}
}

// firstBlock is the oldest commit up to j that may not ship when j is released,
// nil when all may.
func (r *reviews) firstBlock(j int) *Block {
	for i := 0; i <= j; i++ {
		if b := r.block(i, j); b != nil {
			b.Commit, b.Tasks = &r.line.Commits[i], r.tasks[i]
			return b
		}
	}
	return nil
}

func (r *reviews) block(i, j int) *Block { return r.blockOf(r.tasks[i], i, j) }

// blockOf is block as if the commit at i named only these tasks.
func (r *reviews) blockOf(tasks []string, i, j int) *Block {
	if h := r.holds[i]; h != nil {
		return &Block{Reason: ReasonHold, Detail: h.Reason}
	}
	if r.line.Commits[i].ShipsNothing() {
		return nil // nothing of it is deployed, so no review of its task can be about it
	}
	if r.isAlone(i) {
		return r.blockAlone(i, j)
	}
	ok := len(tasks) > 0
	missing := ""
	inForce, ended := r.inForce(i, j), r.saysEnded(i, j)
	for _, key := range tasks {
		v := r.newest(key, i, j)
		if v != nil && r.addsNothingTo(key, i, v) {
			continue // what was refused is another commit, accepted since; this one adds nothing
		}
		if v != nil && !v.OK && (!inForce || !r.approvals[i].At.After(v.At)) && !r.stands(key, i, j) {
			if o := r.latest(key, i, j, true); o != nil && o.At.After(v.At) {
				return &Block{Reason: ReasonBack, Detail: "the newest review of " + key + " that counts sent it back: " + unknownReviewer(key) + ended}
			}
			if r.covered(key, i, j) == nil && r.okAt[key].After(v.At) {
				// The refused work was fixed and accepted; this came after it.
				return &Block{Reason: ReasonNoReview, Detail: "no review of " + key + " covers this commit" + ended}
			}
			return &Block{Reason: ReasonBack, Detail: "the newest review of " + key + " sent it back" + r.stillAccepted(v) + ended}
		}
		if v == nil {
			ok = false
			if missing == "" {
				missing = key
			}
		}
	}
	switch {
	case ok || inForce:
		return nil
	case r.needsNoReview(i):
		return nil
	case r.latest(missing, i, j, true) != nil:
		return &Block{Reason: ReasonNoReview, Detail: unknownReviewer(missing) + ended}
	case r.unbound[missing]:
		return &Block{Reason: ReasonNoReview, Detail: "the ok of " + missing + " names no commit" + ended}
	case r.elsewhere[missing]:
		return &Block{Reason: ReasonNoReview, Detail: "no review of " + missing + " covers this commit: its ok names a commit without a task and speaks for that one only" + ended}
	}
	return &Block{Reason: ReasonNoReview, Detail: "no review of " + missing + " covers this commit" + ended}
}

// addsNothingTo: the work of the task that v sent back was accepted since, and the
// commit at i, which needs no review of its own, was not what v refused.
func (r *reviews) addsNothingTo(key string, i int, v *Verdict) bool {
	return !v.OK && r.needsNoReview(i) && r.okAt[key].After(v.At) && !r.refused(key, i)
}

// needsNoReview: a merge that only brings its parents together, which are judged
// on their own and come before it, or a commit that changes only texts, see
// model.TextOnly for the paths. One of code that the deploy does not ship still needs
// its own, though nothing waits for it. A hold stops both, a "back" only the merge.
func (r *reviews) needsNoReview(i int) bool {
	c := &r.line.Commits[i]
	return c.CleanMerge || c.TextOnly
}

// refusedMerges gives a clean merge the task of a "back" that names it: the two
// sides can be right alone and wrong together. Without it such a merge has
// nothing to be reviewed. So does a commit of a pull request, which needs no ok of
// the other tasks its title names, and one of texts, which it does not stop.
func (r *reviews) refusedMerges(verdicts []Verdict, mergeOf map[int][]Merge) {
	answered := laterOKs(verdicts)
	for k := range verdicts {
		v := &verdicts[k]
		if v.OK || v.SHA == "" {
			continue
		}
		i := r.positionOf(v, mergeOf)
		if i >= 0 && r.onlyNamed(v, i, mergeOf) && answered[v.TaskKey].After(v.At) {
			continue // a task its title only names was accepted since, on its own branch
		}
		if i >= 0 && (r.needsNoReview(i) || r.ofPull[i]) && !slices.Contains(r.tasks[i], v.TaskKey) {
			r.tasks[i] = append(r.tasks[i], v.TaskKey)
		}
	}
}

// covered is the latest verdict that counts and speaks for the commit at i in a
// release of j.
func (r *reviews) covered(key string, i, j int) *Verdict { return r.latest(key, i, j, false) }

// latest is covered, or with void the latest ok there that does not count.
func (r *reviews) latest(key string, i, j int, void bool) *Verdict {
	var out *Verdict
	for _, c := range r.covers[i] {
		if c.TaskKey == key && c.pos <= j && c.Void() == void && (out == nil || !c.At.Before(out.At)) {
			out = c.Verdict
		}
	}
	return out
}
