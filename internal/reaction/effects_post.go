package reaction

import (
	"context"
	"errors"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// post says the verdict of a run on the task. The commit can have turned out not to be
// work of the task, and an ok of another reviewer can have come
// after the run gave its back: then that is looked at once more, before it moves the task.
func (e *Effects) post(ctx context.Context, r *Record) error {
	if r.foreign() && r.FileFollowUps && e.File != nil && len(r.Verdict.ToFile(0)) > 0 {
		said := *r.Verdict // filed only now that it is stored; a retry finds the findings filed
		if err := e.File(ctx, r, &said); err != nil {
			return err
		}
		r.Verdict = &said
	}
	if e.OKStands != nil && !r.foreign() {
		said := *r.Verdict
		if err := e.OKStands(ctx, r, &said); err != nil {
			return err
		}
		late := said.Late && !r.Verdict.Late // a back of another reviewer came since the verdict was saved
		// Stored first, so that a retry after the comment does not move the task.
		if said.Foreign || late || r.State == StateBack && r.Verdict.Verdict == taskmodel.ReviewBack && said.Late {
			if err := e.Records.Beside(ctx, r.ID, &said); err != nil {
				return err
			}
			r.Verdict = &said
			switch {
			case said.LeftBack():
				r.State = StateBack // the other back stands, and this review holds with it
			case said.Verdict == taskmodel.ReviewOK:
				r.State = StateOK
			}
		} else if said.FollowUpTask != "" || len(said.FollowUps) > 0 { // filed just now: the comment names the task and fits
			v := *r.Verdict
			v.FollowUpTask, v.FollowUps = said.FollowUpTask, said.FollowUps
			r.Verdict = &v
		}
	}
	a := r.Last()
	if a == nil || a.Session != "" || r.Taken {
		return e.Tasks.Review(ctx, r.TaskID, r.Verdict)
	}
	// The id of its run tells the count that it is said, and a retry posts nothing twice.
	err := e.Tasks.Review(taskmodel.WithReviewFiling(ctx, a.RunID), r.TaskID, r.Verdict)
	if err != nil && !errors.Is(err, task.ErrCommentExists) {
		return err
	}
	return e.Records.Published(ctx, r.ID, a.RunID)
}
