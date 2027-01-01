package reaction

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// RoundOf is the number that the next review of the task has: one more than the reviews
// of WithSaved that have a verdict.
func RoundOf(ctx context.Context, records ByTask, taskID bson.ObjectID, comments []*taskmodel.Comment, own ...string) (int, error) {
	all, err := WithSaved(ctx, records, taskID, comments, own...)
	if err != nil {
		return 0, err
	}
	return taskmodel.ReviewsBefore(all, bson.NilObjectID) + 1, nil
}

// WithSaved are the comments of a task and, as comments, the saved verdicts of hosted runs
// that no comment says yet, oldest first. own are the ids of the review being judged: its
// comment and its run, which are left out.
func WithSaved(ctx context.Context, records ByTask, taskID bson.ObjectID, comments []*taskmodel.Comment, own ...string) ([]*taskmodel.Comment, error) {
	out := slices.DeleteFunc(slices.Clone(comments), func(c *taskmodel.Comment) bool { return slices.Contains(own, c.ID.Hex()) })
	if records == nil {
		return out, nil
	}
	all, err := records.ByTask(ctx, taskID)
	if err != nil {
		return nil, fmt.Errorf("load the saved verdicts: %w", err)
	}
	for i := range all {
		if r := &all[i]; r.unpublished(comments) && !slices.Contains(own, r.VerdictID()) {
			out = append(out, r.asComment())
		}
	}
	taskmodel.ByDecision(out)
	return out, nil
}

// asComment is the comment that the verdict of r will be, under the id of its run.
func (r *Record) asComment() *taskmodel.Comment {
	id := r.Last().RunID
	return &taskmodel.Comment{ID: id, TaskID: r.TaskID, Type: taskmodel.CommentReview, AuthorID: "run:" + id.Hex(), Review: r.Verdict, CreatedAt: r.Verdict.DecidedAt}
}

// unpublished: the verdict of a hosted run counts and no comment was made for it. A session
// stores its comment before its record. A record without DecidedAt is from before its
// comment had the id of the run: the comment alone counts.
func (r *Record) unpublished(comments []*taskmodel.Comment) bool {
	a := r.Last()
	if r.Verdict == nil || r.ForRelease || r.Taken || !r.Verdict.Decides() || a == nil || a.Session != "" {
		return false
	}
	if r.Verdict.DecidedAt.IsZero() || r.SaidRun == a.RunID {
		return false
	}
	id := a.RunID.Hex()
	return !slices.ContainsFunc(comments, func(c *taskmodel.Comment) bool { return c.ID.Hex() == id })
}
