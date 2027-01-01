// Package prtasks ties a pull request to every task that has a commit in it, not only
// to the one that its branch names: each of them waits for the merge and closes with it.
// The commits are those between the base and the head commits of the pull request. The pushes cannot tell, for after a
// forced push nothing says which of the older commits stayed. It is read in the waiter,
// after each event of the pull request.
package prtasks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Input names a pull request of a project. PR is as an event or a record had it: its
// state, base and head are read again.
type Input struct {
	TenantID   string        `json:"tenantID"`
	ProjectID  bson.ObjectID `json:"projectID"`
	ProjectKey string        `json:"projectKey"`
	PR         model.PR      `json:"pr"`
	// Last: a list that is behind is not read again after this time.
	Last bool `json:"last,omitempty"`
	// Callback: a label event asks, so a revision that is read or being read needs nothing.
	Callback bool `json:"callback,omitempty"`
}

// revision is what a read depends on: another head, base or state is another one.
func revision(head, base, baseSHA, state string) string {
	return head + " " + base + " " + baseSHA + " " + state
}

func (in *Input) revision() string {
	return revision(in.PR.HeadSHA, in.PR.Base, in.PR.BaseSHA, in.PR.State)
}

func (in *Input) workflowID() string {
	return fmt.Sprintf("prtasks-%s-%s-%d", in.ProjectID.Hex(), strings.ToLower(in.PR.Repo), in.PR.Number)
}

// Pulls answers how a pull request is on GitHub now. The error can be
// delivery.ErrNoAccess.
type Pulls interface {
	Pull(ctx context.Context, tenantID, repo string, number int) (model.LivePull, error)
}

// Tasks finds a task of the tenant by its key.
type Tasks interface {
	FindByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// Activity reads the commits and ties the tasks.
type Activity struct {
	GitHub  prcommits.GitHub
	Pulls   Pulls
	Records delivery.Storage
	Tasks   Tasks
	Merged  delivery.MergeLooks
}

// Run is safe to repeat. What it reads from GitHub can be older or newer than in.PR, so
// the result names the revision that was compared.
func (a *Activity) Run(ctx context.Context, in Input) (Result, error) { //nolint:gocritic // an activity takes its input by value
	if in.TenantID == "" || in.ProjectID.IsZero() || in.ProjectKey == "" {
		return Result{}, temporal.NewNonRetryableApplicationError("bad input", "BadInput", nil)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	live, err := a.Pulls.Pull(ctx, in.TenantID, in.PR.Repo, in.PR.Number)
	if err != nil {
		return Result{}, a.gaveUp(ctx, &in, fmt.Errorf("read PR #%d: %w", in.PR.Number, err))
	}
	if live.State != model.PROpen {
		if err = a.settle(ctx, &in, &live); err != nil {
			return Result{}, err
		}
	}
	list, all, err := a.list(ctx, &in, &live)
	if err != nil {
		return Result{}, a.gaveUp(ctx, &in, err)
	}
	if len(list) == 0 && all {
		if in.Last {
			return Result{Behind: true}, a.lookUnproven(ctx, &in)
		}
		return Result{Behind: true}, nil
	}
	recs, err := a.records(ctx, &in)
	if err != nil {
		return Result{}, err
	}
	read := Result{Read: revision(live.SHA, live.Base, live.BaseSHA, live.State)}
	src := in.PR
	if i := slices.IndexFunc(recs, func(d model.Delivery) bool { return d.FindPR(in.PR.Repo, in.PR.Number).OfTask(d.TaskKey) }); i >= 0 {
		src = *recs[i].FindPR(in.PR.Repo, in.PR.Number) // it has the holds
	}
	src.State, src.Base, src.HeadSHA = live.State, live.Base, live.SHA
	if live.Merge != "" {
		src.MergeSHA = live.Merge
	}
	if src.State == model.PRMerged && len(src.Commits) == 0 && all {
		src.Commits = prcommits.Under(list, src.HeadSHA)
	}
	work := a.work(&in, list)
	for key, sha := range work {
		if err = a.tie(ctx, &in, &src, key, sha); err != nil {
			return Result{}, err
		}
	}
	if err = a.dropSquash(ctx, &in, &src); err != nil {
		return Result{}, err
	}
	if !all {
		return read, a.lookUnproven(ctx, &in) // the commit of a task can be one that is not listed
	}
	for i := range recs {
		if err = a.wentIn(ctx, &in, &recs[i], &src); err != nil {
			return Result{}, err
		}
		if err = a.untie(ctx, &in, &recs[i], work); err != nil {
			return Result{}, err
		}
	}
	return read, nil
}

// gaveUp makes a missing access final, after the looks that no later read will ask for.
// Any other error of GitHub is tried again.
func (a *Activity) gaveUp(ctx context.Context, in *Input, err error) error {
	if errors.Is(err, prcommits.ErrNoAccess) || errors.Is(err, delivery.ErrNoAccess) {
		if failed := a.lookUnproven(ctx, in); failed != nil {
			return failed
		}
		return temporal.NewNonRetryableApplicationError(err.Error(), "NoAccess", err)
	}
	return err
}

func (a *Activity) records(ctx context.Context, in *Input) ([]model.Delivery, error) {
	recs, err := a.Records.WithPR(ctx, in.ProjectID, in.PR.Number)
	if err != nil {
		return nil, fmt.Errorf("find the records of PR #%d: %w", in.PR.Number, err)
	}
	return slices.DeleteFunc(recs, func(d model.Delivery) bool { return d.FindPR(in.PR.Repo, in.PR.Number) == nil }), nil
}

// work is the last commit of each task in the list, without the tasks of the branch:
// all of the pull request is theirs. The merge or squash of another pull request in it,
// as on a branch that collects several, proves nothing: its title only repeats what
// people wrote, and that pull request held its own tasks.
func (a *Activity) work(in *Input, list []prcommits.Commit) map[string]string {
	out := map[string]string{}
	for i := range list {
		title, _, _ := strings.Cut(list[i].Message, "\n")
		if taskkey.IsPRMerge(strings.TrimSpace(title)) {
			continue
		}
		for _, key := range taskkey.OfWork(list[i].Message, in.ProjectKey) {
			if !in.PR.OfTask(key) {
				out[key] = list[i].SHA
			}
		}
	}
	return out
}

func (a *Activity) tie(ctx context.Context, in *Input, src *model.PR, key, sha string) error {
	task, err := a.Tasks.FindByKey(ctx, key)
	if errors.Is(err, taskdomain.ErrTaskNotFound) || err == nil && task.ProjectID != in.ProjectID {
		return nil
	}
	if err != nil {
		return fmt.Errorf("find task %s: %w", key, err)
	}
	of := &model.Delivery{TaskID: task.ID, TaskKey: task.Key, ProjectID: task.ProjectID}
	d, _, err := delivery.Change(ctx, a.Records, of, func(d *model.Delivery) bool {
		if !d.TieWork(src, sha) {
			return false
		}
		d.UpdatedAt = utc.Now()
		return true
	})
	if err != nil {
		return err
	}
	if src.State == model.PROpen {
		return nil
	}
	return a.look(ctx, d)
}

// untie takes the pull request out of a record whose task has no commit in it any more.
// One of a branch that is not known may be the task's own (model.StrayPR), so it stays.
func (a *Activity) untie(ctx context.Context, in *Input, d *model.Delivery, work map[string]string) error {
	p := d.FindPR(in.PR.Repo, in.PR.Number)
	if p.OfTask(d.TaskKey) || work[d.TaskKey] != "" || p.Branch == "" && p.Work == "" {
		return nil
	}
	gone := func(_ *model.Delivery, p *model.PR) bool {
		return p.Number == in.PR.Number && strings.EqualFold(p.Repo, in.PR.Repo)
	}
	return delivery.Untie(ctx, a.Merged, gone, func(fn func(*model.Delivery) bool) (*model.Delivery, error) {
		now, _, err := delivery.Change(ctx, a.Records, d, func(d *model.Delivery) bool {
			if !fn(d) {
				return false
			}
			d.UpdatedAt = utc.Now()
			return true
		})
		return now, err
	})
}
