package tierlabel

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
)

type pullRequest struct {
	repo   string
	number int
}

// pullRequests are those of the record that are not merged: of the task's branch, with a
// commit of the task, and those that iamhero opened. One that the record has as closed
// is among them: the event of a reopening can be lost.
func pullRequests(rec *model.Delivery) []pullRequest {
	var out []pullRequest
	add := func(repo string, number int) {
		pr := pullRequest{repo: strings.ToLower(repo), number: number}
		if i := prOf(rec, pr); i >= 0 {
			if rec.PRs[i].State == model.PRMerged || rec.PRs[i].Fork {
				return
			}
		}
		if !slices.Contains(out, pr) {
			out = append(out, pr)
		}
	}
	for i := range rec.PRs {
		if p := &rec.PRs[i]; p.Branch == taskkey.Branch(rec.TaskKey) || p.Work != "" {
			add(p.Repo, p.Number)
		}
	}
	for _, p := range rec.Opened {
		add(p.Repo, p.Number)
	}
	return out
}

func prOf(rec *model.Delivery, pr pullRequest) int {
	return slices.IndexFunc(rec.PRs, func(p model.PR) bool { return p.Number == pr.number && strings.EqualFold(p.Repo, pr.repo) })
}

// tied is what the records say of a pull request now.
type tied struct {
	// owners say the labels: the task of its branch alone, else every task tied to it.
	owners []*taskmodel.Task
	// projects have it, so one of them may open the repo; the owners' come first.
	projects []bson.ObjectID
}

// owners reads who has pr, in any project of the tenant. A deleted task owns nothing.
func (a *Activity) owners(ctx context.Context, pr pullRequest) (tied, error) {
	var out tied
	all, err := a.Records.HoldingPR(ctx, pr.number)
	if err != nil {
		return out, fmt.Errorf("find the tasks of the pull request: %w", err)
	}
	var branch *taskmodel.Task
	for i := range all {
		d := &all[i]
		at, own := prOf(d, pr), false
		if at >= 0 {
			if d.PRs[at].Fork || d.PRs[at].State == model.PRMerged {
				continue
			}
			own = d.PRs[at].Branch == taskkey.Branch(d.TaskKey)
		}
		opened := slices.ContainsFunc(d.Opened, func(o model.OpenedPR) bool { return o.Number == pr.number && strings.EqualFold(o.Repo, pr.repo) })
		if !own && !opened && (at < 0 || d.PRs[at].Work == "") {
			continue
		}
		out.projects = append(out.projects, d.ProjectID)
		t, err := a.Tasks.FindByID(ctx, d.TaskID)
		var gone *errx.Error
		if errors.As(err, &gone) && gone.Kind() == errx.KindNotFound {
			continue
		}
		if err != nil {
			return out, fmt.Errorf("load the task: %w", err)
		}
		if own {
			branch = t
		}
		out.owners = append(out.owners, t)
	}
	if branch != nil {
		out.owners, out.projects = []*taskmodel.Task{branch}, append([]bson.ObjectID{branch.ProjectID}, out.projects...)
	}
	return out, nil
}

// writer is the one task whose workflow writes a pull request, so that two never cross.
func writer(owners []*taskmodel.Task) bson.ObjectID {
	return slices.MinFunc(owners, func(a, b *taskmodel.Task) int { return strings.Compare(a.ID.Hex(), b.ID.Hex()) }).ID
}

func finished(t *taskmodel.Task) bool {
	return t.Status == taskmodel.StatusDone || t.Status == taskmodel.StatusCancelled
}

// syncPR writes the labels of one pull request.
func (a *Activity) syncPR(ctx context.Context, tenantID string, rec *model.Delivery, pr pullRequest) error {
	has, err := a.owners(ctx, pr)
	if err != nil || len(has.owners) == 0 {
		return err
	}
	if id := writer(has.owners); id != rec.TaskID {
		if err = a.Looks.Look(ctx, tenantID, id); err != nil {
			return fmt.Errorf("ask the writer of the pull request: %w", err)
		}
		return nil
	}
	var want []string
	for _, t := range has.owners {
		names, err := a.labels(ctx, t)
		if err != nil {
			return err
		}
		for _, n := range names {
			if !slices.Contains(want, n) {
				want = append(want, n)
			}
		}
	}
	return a.label(ctx, tenantID, has.projects, has.owners[0], pr, want)
}

// labels are those the tier of the task asks for; without a known name it is unknown.
func (a *Activity) labels(ctx context.Context, t *taskmodel.Task) ([]string, error) {
	view, err := a.Tiers.TaskView(ctx, t)
	if err != nil {
		return nil, fmt.Errorf("read the tier of the task: %w", err)
	}
	var out []string
	if view.Effective.Applies {
		for _, name := range view.Effective.Names {
			out = append(out, prefix+name)
		}
	}
	if len(out) == 0 {
		out = []string{unknown}
	}
	return out, nil
}
