package reaction

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// Trains queues the tests that a commit needs. Plan returns the heads that wait for none.
type Trains interface {
	// Begin takes the turn of the task: a plan that began before it stores nothing any more.
	Begin(ctx context.Context, tenantID string, taskID bson.ObjectID) (turn int64, err error)
	// Settle says that everything asked for up to that number is planned, and ends the turn.
	Settle(ctx context.Context, tenantID string, taskID bson.ObjectID, asked, turn int64) error
	// Named reports whether one of the repos names tests, also in a file that cannot be used.
	Named(ctx context.Context, tenantID string, repos []string) (bool, error)
	// Pending reports whether something that was asked for is not planned.
	Pending(ctx context.Context, tenantID string, taskID bson.ObjectID) (bool, error)
	Plan(ctx context.Context, a *testtrain.Asked) (ready []testtrain.Head, err error)
}

// beginTests is the turn of this plan, 0 without tests.
func (k *Worker) beginTests(ctx context.Context, in *PlanInput) (int64, error) {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil {
		return 0, temporal.NewNonRetryableApplicationError("bad review plan input", "BadInput", err)
	}
	if k.Trains == nil {
		return 0, nil
	}
	return k.Trains.Begin(ctx, in.TenantID, id)
}

// settleTests ends the wait for this plan: the tests of its commits are known.
func (k *Worker) settleTests(ctx context.Context, in *PlanInput, turn int64) error {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if k.Trains == nil || err != nil {
		return err
	}
	return k.Trains.Settle(ctx, in.TenantID, id, in.Asked, turn)
}

// holdsTests reports whether the tests of a plan that failed stay unknown, so that it has to
// be tried again. In a project that names none nothing waits for it.
func (k *Worker) holdsTests(ctx context.Context, t *taskmodel.Task, in *PlanInput) (bool, error) {
	if k.Trains == nil || taskmodel.IsClosed(t.Status) {
		return false, nil
	}
	if open, err := k.Trains.Pending(ctx, in.TenantID, t.ID); err != nil || !open { // it failed after its tests were planned
		return false, err
	}
	repos, err := k.Planner.Settings.Repos(ctx, t.ProjectID)
	if err != nil {
		return false, fmt.Errorf("list the project's repos: %w", err)
	}
	if named, nerr := k.Trains.Named(ctx, in.TenantID, repos); nerr != nil || named {
		return true, nil //nolint:nilerr // GitHub is away: nobody knows, so it is tried again
	}
	turn, err := k.beginTests(ctx, in)
	if err != nil {
		return false, err
	}
	return false, k.settleTests(ctx, in, turn)
}

// tested queues the tests of what was planned and returns the records that may start now:
// a review starts only when the tests of its commit passed. The end of the last job starts
// the others, see StartTested.
func (k *Worker) tested(ctx context.Context, t *taskmodel.Task, in *PlanInput, turn int64, open []*Record, patient bool, did *result) ([]*Record, error) {
	if k.Trains == nil {
		return open, nil
	}
	over := slices.DeleteFunc(slices.Clone(open), func(r *Record) bool { return r.State == StateRequested })
	a, missing, err := k.asksTests(ctx, t, in, open, patient, did)
	if err != nil {
		return over, err
	}
	if len(a.Heads) == 0 && len(a.Keep) == 0 {
		return open, missing
	}
	a.Turn = turn
	ready, err := k.Trains.Plan(ctx, a)
	if onlyKinds(err) { // the same file says the same again
		err = temporal.NewNonRetryableApplicationError(err.Error(), "BadKinds", err)
	}
	may := slices.DeleteFunc(slices.Clone(open), func(r *Record) bool {
		return r.State == StateRequested && !slices.ContainsFunc(ready, func(h testtrain.Head) bool { return h.Repo == r.Repo && h.SHA == r.SHA })
	})
	if err != nil {
		return may, err
	}
	return may, missing
}

// onlyKinds: every part of err is a file of tests that cannot be used.
func onlyKinds(err error) bool {
	if all, ok := err.(interface{ Unwrap() []error }); ok { //nolint:errorlint // the parts are looked at one by one
		if parts := all.Unwrap(); !slices.Contains(parts, testtrain.ErrKinds) {
			return !slices.ContainsFunc(parts, func(e error) bool { return !onlyKinds(e) })
		}
	}
	return errors.Is(err, testtrain.ErrKinds)
}

// asksTests names the commits: those whose review waits, or, when nothing asks for a
// review, those of the hand-over. missing is an ErrNoCommit of a part of them.
func (k *Worker) asksTests(ctx context.Context, t *taskmodel.Task, in *PlanInput, open []*Record, patient bool, did *result) (a *testtrain.Asked, missing, err error) {
	p := k.Planner
	a = &testtrain.Asked{TenantID: in.TenantID, ProjectID: t.ProjectID, TaskID: t.ID, Person: in.Person, Round: t.Round(), InReview: t.WorkStatus() == taskmodel.StatusReview, Keep: map[string][]string{}}
	report, err := p.Reports.LastHandOver(ctx, t.ID)
	if err != nil {
		return nil, nil, err
	}
	if report != nil {
		a.HandOver = report.ID
	}
	rec, err := p.delivered(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	add := func(repo, sha string, commits []string) {
		if !slices.ContainsFunc(a.Heads, func(h testtrain.Head) bool { return h.Repo == repo && h.SHA == sha }) {
			a.Heads = append(a.Heads, testtrain.Head{Repo: repo, SHA: sha, PR: pullOf(rec, repo, sha), Commits: commits})
		}
	}
	for _, r := range open {
		if r.State == StateRequested {
			add(r.Repo, r.SHA, r.Commits)
		}
	}
	wanted, _, err := p.wanted(ctx, t)
	if len(wanted) > 0 || err != nil || in.OnlyFixes {
		if err != nil && !errors.Is(err, ErrTierPending) {
			return nil, nil, err
		}
		all, aerr := p.Store.ByTask(ctx, t.ID)
		if aerr != nil {
			return nil, nil, aerr
		}
		for i := range all {
			if !all[i].Stale {
				a.Keep[all[i].Repo] = append(a.Keep[all[i].Repo], all[i].SHA)
			}
		}
		return a, nil, nil // what is missing was said by the plan of the reviews
	}
	// No setting and no tier asks for a review, so without tests the commits are nobody's business: one
	// that cannot be found is said only when it had to be tested.
	repos, err := p.Settings.Repos(ctx, t.ProjectID)
	if err != nil {
		return nil, nil, fmt.Errorf("list the project's repos: %w", err)
	}
	if named, nerr := k.Trains.Named(ctx, in.TenantID, repos); nerr != nil || !named {
		return a, nil, nerr
	}
	work, waits, err := p.handedOver(ctx, t, in.Head)
	did.waits = did.waits || len(waits) > 0
	if err != nil && (patient || !errors.Is(err, ErrNoCommit)) {
		return nil, nil, err
	}
	for _, w := range work {
		for _, one := range w.reviewed() {
			add(w.repo, one.sha, one.commits)
		}
	}
	return a, err, nil
}

// pullOf is the open pull request with that last commit, 0 = none.
func pullOf(rec *deliverymodel.Delivery, repo, sha string) int {
	for i := range rec.PRs {
		if pr := &rec.PRs[i]; pr.State == deliverymodel.PROpen && pr.HeadSHA == sha && strings.EqualFold(pr.Repo, repo) {
			return pr.Number
		}
	}
	return 0
}

// StartTested starts the reviews of the commit of a train whose tests passed. One that
// runs, that is over, or whose commit was replaced is left alone.
func (k *Worker) StartTested(ctx context.Context, tr *testtrain.Train) error {
	all, err := k.Planner.Store.ByTask(ctx, tr.TaskID)
	if err != nil {
		return err
	}
	for i := range all {
		if r := &all[i]; r.State == StateRequested && !r.Stale && r.Repo == tr.Repo && r.SHA == tr.SHA {
			if err = k.Launch(ctx, r); err != nil {
				return fmt.Errorf("start the review of %s: %w", r.ShortSHA(), err)
			}
		}
	}
	return nil
}
