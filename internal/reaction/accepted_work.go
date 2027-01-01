package reaction

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// lacksOK names a commit that no record is about and that the verdicts on the task do not
// accept, "" when they do: the ok of a review that start_review asked for leaves none. A security review
// looks for something else than the others, so no ok stands for it.
func (g *Gate) lacksOK(ctx context.Context, taskID bson.ObjectID, rec *deliverymodel.Delivery, kind string) func(what, sha string) (string, error) {
	var said []*taskmodel.Comment
	read := false
	lines := delivery.Lines(rec)
	return func(what, sha string) (string, error) {
		if g.Said == nil || kind == tasktier.ReviewSecurity {
			return what, nil
		}
		if !read {
			var err error
			if said, err = g.Said.FindByTaskID(ctx, taskID); err != nil {
				return "", fmt.Errorf("load the verdicts: %w", err)
			}
			read = true
		}
		ok, back := taskmodel.HasOK(said, sha, lines, kind == tasktier.ReviewCodex)
		if !ok {
			all, more, err := g.withElsewhere(ctx, taskID, said, rec, sha, kind == tasktier.ReviewCodex)
			if err != nil {
				return "", err
			}
			if there, _ := taskmodel.HasOK(all, sha, more, kind == tasktier.ReviewCodex); there {
				return "", nil
			}
		}
		switch {
		case ok:
			return "", nil
		case back != "":
			return fmt.Sprintf("%s, with a back on %s that no ok answers,", what, back[:min(8, len(back))]), nil
		}
		return what, nil
	}
}

// allWork lists the work of a task whose last hand-over named none: what other reports
// name, and the last commits of its own pull requests, see ofTask. A commit that a push
// replaced, or that only a closed pull request has, is no work any more. What only names
// the task, in a title or a message, never was: no review could answer for it.
func allWork(rec *deliverymodel.Delivery, reported []string) []string {
	return slices.DeleteFunc(everyEnd(rec), func(sha string) bool { return !ofTask(rec, sha, reported) })
}

func everyEnd(rec *deliverymodel.Delivery) []string {
	var out, inPR []string
	for i := range rec.PRs {
		pr := &rec.PRs[i]
		below, _ := rec.Trail(pr)
		inPR = append(slices.Concat(inPR, pr.Commits, below, delivery.ReplacedIn(rec, pr)), pr.HeadSHA)
		if pr.State != deliverymodel.PRClosed && pr.HeadSHA != "" {
			out = append(out, pr.HeadSHA)
		}
	}
	for i := range rec.Commits {
		if c := &rec.Commits[i]; c.OnDefault || !slices.Contains(inPR, c.SHA) {
			out = append(out, c.SHA)
		}
	}
	return out
}

// ofOthers: the commit is known as the work of others. A review of it that is stored since
// before that was known holds no close. A head that a push replaced is not that.
func (g *Gate) ofOthers(ctx context.Context, t *taskmodel.Task, sha string) (bool, error) {
	reported, err := g.reported(ctx, t)
	if err != nil {
		return false, err
	}
	of, err := delivery.Whose(ctx, g.Plan.Deliveries, t.ID, reported, sha)
	return !of.Own && of.Elsewhere, err
}

func (g *Gate) reported(ctx context.Context, t *taskmodel.Task) ([]string, error) {
	shas, err := g.Plan.Reports.Reported(ctx, t.ID)
	if err != nil {
		return nil, fmt.Errorf("load the reported commits: %w", err)
	}
	return shas, nil
}
