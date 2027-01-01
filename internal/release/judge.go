// Package release says which commit of a project's default branch may ship, and
// what holds the rest.
//
// judge.go is the whole decision, as pure functions of stored facts: no I/O, so
// each rule has a table test and can be read in one place.
package release

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Verdict is one review verdict of a task.
type Verdict struct {
	TaskKey string
	SHA     string // the commit that was reviewed, "" when the review named none
	OK      bool
	// Unknown: iamhero does not know which session gave it, so an ok may be the
	// author's own and does not count. A refusal does.
	Unknown bool
	// Codex: a Codex session gave it. Only such an ok accepts a commit that names
	// no task: nothing says who wrote it, so any Claude session could be the author.
	Codex bool
	// By and TakesBack count for a merge alone, see StandingBack. TakesBack is the commit
	// whose ok a "back" without SHA takes back.
	By        taskmodel.Reviewer
	TakesBack string
	// CommitOnly: it is about the commit SHA and says nothing about the task.
	CommitOnly bool
	// Report is the hand-over without a commit that was reviewed, zero for any other verdict.
	Report bson.ObjectID
	// Late: of a report verdict, one that is a record only.
	Late bool
	// Owner: it is an approval of the owner, see withAccepted. It speaks for what its
	// commit is built on, never for the merge of a pull request that ends with it.
	Owner bool
	// Stands: a person gave that approval, so a later review does not end it.
	Stands bool
	At     time.Time
}

// Void: an ok that does not count.
func (v *Verdict) Void() bool { return v.OK && v.Unknown }

// Merge is a merged pull request: SHA is the commit it made on the branch, Head
// the last commit of the pull request.
type Merge struct {
	TaskKey, SHA, Head string
	// Commits are the other commits known of it, also heads that a push replaced.
	Commits []string
	// Own: its branch is named after the task, so it is the task's work. A task
	// that only its title names has no part in it.
	Own bool
}

// Unmerged is a pull request that is open, or was closed without a merge.
type Unmerged struct {
	TaskKey string
	Commits []string // all known of it, the head too
}

// Facts is everything the decision needs.
type Facts struct {
	Line *model.Line
	// Checks are the names that must have succeeded at the commit that ships.
	Checks   []string
	Verdicts []Verdict
	Merges   []Merge
	Unmerged []Unmerged
	Marks    []model.Mark
}

// Reason says why a commit does not ship.
type Reason string

const (
	ReasonHold       Reason = "hold"
	ReasonBack       Reason = "review_back"
	ReasonNoTask     Reason = "no_task"
	ReasonNoReview   Reason = "not_reviewed"
	ReasonNotGreen   Reason = "checks"
	ReasonProduction Reason = "production"
)

// Block is what stands in the way. Commit is nil when it is not about one.
type Block struct {
	Reason Reason
	Commit *model.Commit
	Tasks  []string
	Detail string
	// Alone: the commit names no task, only a verdict that names it counts.
	Alone bool
}

// Answer is the decision. Candidate is nil when nothing may ship.
type Answer struct {
	Candidate *model.Commit
	// Earlier are the commits before Candidate that may still ship, see earlier.
	Earlier []*model.Commit
	// UpToDate: the head of the branch is on production.
	UpToDate bool
	// Blocked is the first commit that a review or a hold keeps back, or why
	// there can be no candidate at all.
	Blocked *Block
	// Checks is the newest commit that only waits for its checks. With the checks of
	// pull requests it can be an earlier one that the newest waits for.
	Checks *Block
	// PassedOver is the newest commit after the candidate, and before Blocked if
	// there is one, that has green checks and still may not ship.
	PassedOver *PassedOver
}

// State is the answer with what it was computed from.
type State struct {
	// Line is nil when no deploy marker ever named the project's repo.
	Line   *model.Line
	Answer Answer
	// Marks are the open holds and the approvals of the commits after production.
	Marks []model.Mark
	// Merges are the pull requests that made one of these commits.
	Merges []Merge
	// Standings are the commits after production, each with where it stands.
	Standings []Standing
	// Backs are the reviews that sent work back.
	Backs []Verdict
	// Tag is the last tag iamhero put on a candidate, Deploy the newest deploy
	// GitHub told about, DeployCheck the check before the deploy of the tagged commit; nil = none.
	Tag, Deploy, DeployCheck *model.Step
}

// Judge computes the answer.
func Judge(f *Facts) Answer {
	if why := noAnswer(f.Line); why != "" {
		return Answer{Blocked: &Block{Reason: ReasonProduction, Detail: why}}
	}
	if len(f.Line.Commits) == 0 {
		return Answer{UpToDate: true}
	}
	return newReviews(f).judge(f)
}

// Decide is Judge and Standings in one, for the price of one of them.
func Decide(f *Facts) (Answer, []Standing) {
	if noAnswer(f.Line) != "" || len(f.Line.Commits) == 0 {
		a := Judge(f)
		return a, Standings(f, &a)
	}
	r := newReviews(f)
	a := r.judge(f)
	return a, r.standings(f, &a)
}

func (r *reviews) judge(f *Facts) Answer {
	n := len(f.Line.Commits)
	out := Answer{Blocked: r.firstBlock(n - 1)}
	end := n
	if out.Blocked != nil {
		end = f.Line.Find(out.Blocked.Commit.SHA)
	}
	green := newGreens(f)
	// Newest first: the first one that passes everything is the candidate.
	for j := n - 1; j >= 0; j-- {
		c := &f.Line.Commits[j]
		if !c.OnBranch || !f.Line.WasHead(c.SHA) {
			continue
		}
		lacks := green.lacks[j]
		if by := r.firstBlock(j); by != nil {
			if out.PassedOver == nil && j < end && lacks < 0 {
				out.PassedOver = r.passedOver(j, by)
			}
			continue
		}
		if lacks < 0 {
			out.Candidate, out.Earlier = c, r.earlier(f.Line, green, j)
			return out
		}
		if out.Checks == nil {
			c = &f.Line.Commits[lacks]
			out.Checks = &Block{Reason: ReasonNotGreen, Commit: c, Tasks: c.Keys, Detail: green.self[lacks]}
		}
	}
	return out
}

// noAnswer says why the stored commits cannot give a candidate, "" when they can.
func noAnswer(l *model.Line) string {
	switch {
	case l == nil || l.Production == "":
		return "the commit on production is not known yet: no deploy marker named it"
	case l.Base != l.Production && l.Problem != "":
		return "the commits after the last deploy are not read: " + l.Problem
	case l.Base != l.Production:
		return "the commits after the last deploy are being read from GitHub"
	case l.OffBranch:
		return "the commit on production is not on " + l.Branch
	case l.Total > model.MaxCommits:
		return "too many commits after production to judge them"
	}
	return ""
}
