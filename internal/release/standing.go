package release

import (
	"slices"

	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/utc"
)

// Standing is where one commit after production stands.
type Standing struct {
	Commit *model.Commit
	// Tasks are the tasks of the commit, also the one whose pull request made it.
	Tasks []string
	// Own are those of Tasks that the commit names itself or whose pull request made
	// it. The rest it has only because a review of that task sent it back.
	Own []string
	// Alone: the commit names no task and is judged by itself; Tasks then has the
	// one whose review speaks for it.
	Alone bool
	// MayShip: the candidate has the commit.
	MayShip bool
	// Block is what keeps the commit itself back, nil when nothing does.
	Block *Block
	// Unreviewed are those of Tasks whose own review of the commit is missing or
	// does not count. Another task of the commit may have a good one.
	Unreviewed []string
	// After is the earlier commit that keeps this one back, nil when none does.
	After *model.Commit
	// Green: the required checks passed at the commit. A green one without
	// MayShip, Block and After waits for a later commit, such as the one its ok
	// was given for.
	Green bool
	// Unchecked is the earlier commit whose checks this one waits for, nil without one.
	Unchecked *model.Commit
	// Hold and Approval are the marks in force on the commit, nil without one.
	Hold, Approval *model.Mark
	// Approvals are all open ones of the commit, Approval too.
	Approvals []Approval
	// Frees are those of Own with earlier commits that are held and would ship with
	// an approval of the task here. Only on a commit that is approved and that
	// nothing holds itself: its approval is about it alone, or a review sent earlier
	// work back since.
	Frees []Freed
}

// Freed is what an approval of the task at a commit would do for the earlier ones.
type Freed struct {
	TaskKey string
	// After is the oldest commit that would keep this one back all the same, nil when
	// none surely does.
	After *model.Commit
}

// Freed is the one of Frees that is about the task, nil without one.
func (s *Standing) Freed(taskKey string) *Freed {
	for i := range s.Frees {
		if s.Frees[i].TaskKey == taskKey {
			return &s.Frees[i]
		}
	}
	return nil
}

// Standings says where each commit after production stands, in the order of the
// line. a is the answer Judge gave for f.
func Standings(f *Facts, a *Answer) []Standing {
	if f.Line == nil {
		return nil
	}
	return newReviews(f).standings(f, a)
}

func (r *reviews) standings(f *Facts, a *Answer) []Standing {
	n := len(f.Line.Commits)
	unknown := a.Blocked != nil && a.Blocked.Reason == ReasonProduction
	ship := -1
	if a.Candidate != nil {
		ship = f.Line.Find(a.Candidate.SHA)
	}
	out, green := make([]Standing, n), newGreens(f)
	var first *model.Commit // the oldest commit that is kept back
	for i := range out {
		s := &out[i]
		*s = Standing{Commit: &f.Line.Commits[i], Tasks: r.tasks[i], Own: r.named[i], Alone: r.isAlone(i), MayShip: i <= ship, Green: green.self[i] == "", Hold: r.holds[i], Approval: r.approvals[i], Approvals: r.approvalsOf(i)}
		if at := green.lacks[i]; at >= 0 && at != i {
			s.Unchecked = &f.Line.Commits[at]
		}
		switch {
		case s.MayShip:
		case unknown:
			s.Block = a.Blocked
		default:
			s.Block, s.After = r.block(i, n-1), first
			if s.Block == nil {
				continue
			}
			s.Unreviewed = r.unreviewed(s.Block, i, n-1)
			if first == nil {
				first = s.Commit
			}
		}
	}
	r.findFrees(f, out)
	return out
}

// unreviewed are the tasks of the commit at i that miss a review of it in a
// release of j, each judged as if the commit named no other. b is what blocks the
// commit; with one task that is the answer already.
func (r *reviews) unreviewed(b *Block, i, j int) []string {
	if len(r.tasks[i]) == 1 {
		if b.Reason == ReasonNoReview {
			return r.tasks[i]
		}
		return nil
	}
	var out []string
	for _, key := range r.tasks[i] {
		if b := r.blockOf([]string{key}, i, j); b != nil && b.Reason == ReasonNoReview {
			out = append(out, key)
		}
	}
	return out
}

// Standing finds the commit with this full sha, nil when it is not after production.
func (s *State) Standing(sha string) *Standing {
	for i := range s.Standings {
		if s.Standings[i].Commit.SHA == sha {
			return &s.Standings[i]
		}
	}
	return nil
}

// SpeaksFor are the shas of the commits after production that an ok of the task
// at sha accepts, by the rule Judge goes by; nil when there are none, and when
// the commit at sha was not read: what a squash merge put together is not known.
func (s *State) SpeaksFor(taskKey, sha string) []string {
	return s.accepts(Verdict{TaskKey: taskKey, SHA: sha, OK: true, Codex: true, At: utc.Now()})
}

// ApprovalCovers is SpeaksFor of an approval of the owner on the task's page.
func (s *State) ApprovalCovers(taskKey, sha string) []string {
	return s.accepts(Verdict{TaskKey: taskKey, SHA: sha, OK: true, Codex: true, Owner: true, At: utc.Now()})
}

func (s *State) accepts(ok Verdict) []string {
	if s.Line == nil || s.Line.Find(ok.SHA) < 0 {
		return nil
	}
	r := newReviews(&Facts{Line: s.Line, Merges: s.Merges, Verdicts: append(slices.Clone(s.Backs), ok)})
	var out []string
	for i := range r.covers {
		if slices.ContainsFunc(r.covers[i], func(c cover) bool { return c.OK }) {
			out = append(out, s.Line.Commits[i].SHA)
		}
	}
	return out
}

// Bulk reports whether one yes to several commits approves this one: a missing
// ok, and only that, keeps it back. A commit that was sent back or is on hold is
// decided alone, one that nothing holds needs no approval, and nothing is
// approved while production is not known.
func (s *Standing) Bulk() bool {
	return !s.Approved() && s.Reviewable()
}

// Reviewable: an ok review lets the commit ship, so nobody has to ask the owner.
func (s *Standing) Reviewable() bool {
	return s.Hold == nil && s.Block != nil && (s.Block.Reason == ReasonNoReview || s.Block.Reason == ReasonNoTask)
}

// Lacks reports whether a review of this task is what the commit misses. One that
// names no task takes the ok of any, but only of a Codex reviewer.
func (s *Standing) Lacks(taskKey string, codex bool) bool {
	if s.Block != nil && s.Block.Reason == ReasonNoTask {
		return codex
	}
	return slices.Contains(s.Unreviewed, taskKey)
}

// TakesTask reports whether the owner's approval on the page of this task accepts
// the task's work up to the commit. It is about the commit alone when that is of
// another task (a question may name any commit), also when a review of this task
// sent it back, or names no task and is judged alone.
func (s *Standing) TakesTask(taskKey string) bool {
	return !s.Alone && slices.Contains(s.Own, taskKey)
}

// TakesTask is Standing.TakesTask of the commit at i, before anything is judged.
func (f *Facts) TakesTask(i int, taskKey string) bool {
	r := emptyReviews(f)
	r.name(f)
	return slices.Contains(r.named[i], taskKey) // one with a task is not judged alone
}

// Ready: nothing holds the commit itself, so an approval would change nothing.
func (s *Standing) Ready() bool { return !s.Approved() && s.Hold == nil && s.Block == nil }

// Approvable: an approval of the commit would lift the block.
func (b *Block) Approvable() bool {
	return b.Reason == ReasonNoTask || b.Reason == ReasonNoReview || b.Reason == ReasonBack
}
