package reaction

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// ErrNoCommit: the repo has no such commit, or it is not pushed yet.
var ErrNoCommit = errors.New("the commit is not in the repo")

// Commit is a commit as GitHub knows it.
type Commit struct {
	SHA string // full
	At  time.Time
	// WorkAt is when the newest work in it was made: At, except for a merge and
	// for a commit that GitHub made, which tell nothing about the author. There it
	// is the time of the commit they were made on. Zero = not looked for.
	WorkAt time.Time
	// WorkUnknown: there are so many such commits in a row that the work below them
	// was not reached, or none is below them: GitHub made the first commit of the
	// repo. Then nothing says who the author is.
	WorkUnknown bool
}

// madeAt is the time that says who may be the author, zero when nothing does.
func (c Commit) madeAt() time.Time {
	if c.WorkUnknown {
		return time.Time{}
	}
	if c.WorkAt.IsZero() {
		return c.At
	}
	return c.WorkAt
}

// ErrTierPending: the diff of the hand-over is still being read for its tier.
var ErrTierPending = errors.New("the tier of the hand-over is not known yet")

// What the planner reads. Tiers.Reactions answers none when the tier cannot be
// known and ErrTierPending while it is read; gates says whether the project lets
// tiers hold anything.
type (
	// Commits finds a commit by its full or short hash; ErrNoCommit = not there.
	Commits interface {
		Find(ctx context.Context, tenantID, repo, sha string) (Commit, error)
		// Contains reports whether sha is head or was made before it on its branch.
		// head "" is the last commit of the default branch.
		Contains(ctx context.Context, tenantID, repo, head, sha string) (bool, error)
	}
	// Settings are the project's choices.
	Settings interface {
		ReviewEvery(ctx context.Context, projectID bson.ObjectID) (bool, error)
		// Repos are the project's confirmed repos, lower case, the default first.
		Repos(ctx context.Context, projectID bson.ObjectID) ([]string, error)
	}
	// Tiers reads what the task's tier asks for.
	Tiers interface {
		Reactions(ctx context.Context, t *taskmodel.Task) (rs []tasktier.Reaction, gates bool, err error)
	}
	// Reports finds the last hand-over, nil = none, and the commits that any report names.
	Reports interface {
		Reported(ctx context.Context, taskID bson.ObjectID) ([]string, error)
		LastHandOver(ctx context.Context, taskID bson.ObjectID) (*taskmodel.Comment, error)
	}
	// Requests stores the records.
	Requests interface {
		ByTask
		Request(ctx context.Context, r *Record) (stored *Record, isNew bool, err error)
		// Retire makes the records of the repo's other commits stale.
		Retire(ctx context.Context, taskID bson.ObjectID, repo string, keep []string) error
	}
)

// Planner turns the last hand-over of a task into review records.
type Planner struct {
	Commits    Commits
	Settings   Settings
	Tiers      Tiers
	Reports    Reports
	Deliveries delivery.Storage
	Store      Requests
	GitHub     delivery.PRHeads // which pull request moved, see apart; nil: the record counts
	// Said tells whether a hand-over answers a back; nil: it is not looked for.
	Said History
	// Log has why a plan asked for no review; nil: nobody is told.
	Log *zap.Logger
	// Codex reports whether a Codex session can read the work of the task on the
	// person's machines. nil: a Claude run does every check.
	Codex func(ctx context.Context, t *taskmodel.Task, person string) (bool, error)
	Now   func() time.Time                                      // nil: the real time
	Stop  func(ctx context.Context, taskID bson.ObjectID) error // see Stopper; nil: a replaced review ends at its next look
}

// Plan creates the records of the task's last hand-over and returns the ones that still wait for a
// review or hold the task without an ok. Called again it finds the same records. A commit that is not
// on GitHub yet is an ErrNoCommit, a tier that is still read an ErrTierPending: tried later by the caller, who starts what came with the error. With patient false the commits that are there do not wait for a missing one.
// person is who handed the task over: only their machines review it. head may be nil.
func (p *Planner) Plan(ctx context.Context, t *taskmodel.Task, person string, head *Head, patient bool) ([]*Record, error) {
	open, _, err := p.plan(ctx, t, person, head, patient)
	return open, err
}

// plan is Plan, and tells what it did.
func (p *Planner) plan(ctx context.Context, t *taskmodel.Task, person string, head *Head, patient bool) (open []*Record, did *result, err error) {
	did = &result{}
	if open, err = p.records(ctx, t, person, head, patient, did); err == nil {
		p.logged(ctx, t, did)
	}
	return open, did, err
}

func (p *Planner) records(ctx context.Context, t *taskmodel.Task, person string, head *Head, patient bool, did *result) ([]*Record, error) {
	answer, err := p.answered(ctx, t)
	if err != nil {
		return nil, err
	}
	a, pending, err := p.asking(ctx, t, person, answer != nil)
	if err != nil {
		return nil, err
	}
	a.did = did
	if len(a.wanted) == 0 {
		did.skipped = append(did.skipped, "\"review every hand-over\" is off for the project, the tier of the task asks for none, and the last verdict is no back that this answers")
		work, werr := p.hasWork(ctx, t)
		did.idle = !work
		return nil, werr
	}
	work, waits, err := p.handedOver(ctx, t, head)
	if err != nil && (patient || !errors.Is(err, ErrNoCommit)) {
		return nil, err
	}
	did.waits = len(waits) > 0
	if len(work) == 0 && !did.waits {
		did.skipped = append(did.skipped, "it names no commit, and the task has no open pull request in a repo of the project")
	}
	var open []*Record
	var unread error // of pull requests
	for _, w := range work {
		pieces, perr := p.besidePushed(ctx, t, w, a.all)
		if perr != nil {
			return nil, perr
		}
		did.speaks(w, pieces)
		var keep []string
		for i := range pieces {
			of := *a
			if answer != nil && answer.judged(pieces[i].sha) { // it is what was sent back, not the answer
				of.wanted = a.asked
			}
			if len(of.wanted) == 0 {
				did.skipped = append(did.skipped, "commit "+pieces[i].sha[:8]+" has a verdict already")
			}
			pieces[i].quiet = slices.Contains(w.alone, pieces[i].sha)
			got, over, current, rerr := p.request(ctx, &of, w, &pieces[i])
			if errors.Is(rerr, errFinishing) {
				unread, open, keep = errors.Join(unread, rerr), slices.Concat(open, got, over), append(keep, pieces[i].sha)
				continue
			} else if rerr != nil {
				return nil, rerr
			}
			open = append(open, got...)
			// A PR head that was sent back and has a newer commit beside it is
			// the old round: GitHub's word about the push may still be on its way.
			if current || pieces[i].newest {
				keep = append(keep, pieces[i].sha)
				open = append(open, over...)
				continue
			}
			held := len(of.wanted) == 0
			if !held {
				var aerr error
				held, aerr = p.apart(ctx, t, w, pieces[i].sha)
				unread = errors.Join(unread, aerr)
			}
			if held {
				keep = append(keep, pieces[i].sha) // it holds what it held
			}
		}
		if waits.in(w.repo) { // the plan at the end of the wait does it
			continue
		}
		if rerr := p.retire(ctx, t.ID, w.repo, keep); rerr != nil {
			return nil, rerr
		}
	}
	return open, errors.Join(err, pending, unread)
}

// request creates the records of one commit, or finds them. open still wait for a
// review. over ended without an ok and hold the task; they are finished again: one may
// have been advice until now, which moves no task and tells no person. What was done
// already is not repeated. current: a review of the commit waits or said ok. With
// errFinishing over has the earlier review that has to end before this one can start.
func (p *Planner) request(ctx context.Context, a *asking, w *work, one *piece) (open, over []*Record, current bool, err error) {
	t, round := a.task, a.task.Round()
	for _, x := range readers(a.wanted, a.all, one.sha, a.codex) {
		r, isNew, rerr := p.Store.Request(ctx, &Record{
			OwnerID: a.person, TaskID: t.ID, TaskKey: t.Key, ProjectID: t.ProjectID, Repo: w.repo, SHA: one.sha, CommittedAt: one.at, Commits: one.commits, Left: w.left, Skipped: w.skipped, Pushed: one.pushed, PR: one.pr, Quiet: one.quiet, ForRelease: one.forRelease,
			Review: x.Review, AnyModel: x.any, Holds: x.Holds, Source: x.source, State: StateRequested, Round: &round,
		})
		if errors.Is(rerr, errFinishing) {
			over, err = append(over, r), rerr
			continue
		}
		if rerr != nil {
			return nil, nil, false, rerr
		}
		a.did.note(r, isNew)
		current = current || r.State == StateRequested || r.State == StateOK
		if r.State == StateRequested {
			open = append(open, r)
		} else if r.State != StateOK && r.Holds != tasktier.HoldsNone {
			over = append(over, r)
		}
	}
	return open, over, current, err
}
