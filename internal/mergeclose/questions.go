package mergeclose

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// Questions answers the open questions of a task that ask for a merge which was made.
type Questions interface {
	EndMergeQuestions(ctx context.Context, id bson.ObjectID, merged []task.MergedPull) error
}

// endQuestions tells of every merged pull request, also while another one is open and
// while the task is on hold: the question may be all that it waits for.
func (a *Activity) endQuestions(ctx context.Context, rec *model.Delivery) error {
	merged := mergedPulls(rec)
	if a.Questions == nil || len(merged) == 0 {
		return nil
	}
	if err := a.Questions.EndMergeQuestions(ctx, rec.TaskID, merged); err != nil {
		return fmt.Errorf("end the questions that asked for a merge of %s: %w", rec.TaskKey, err)
	}
	return nil
}

func mergedPulls(rec *model.Delivery) []task.MergedPull {
	var out []task.MergedPull
	for i := range rec.PRs {
		if p := &rec.PRs[i]; p.State == model.PRMerged && !p.Fork {
			out = append(out, task.MergedPull{PullRef: taskmodel.PullRef{Repo: p.Repo, Number: p.Number}, SHA: p.MergeSHA})
		}
	}
	return out
}
