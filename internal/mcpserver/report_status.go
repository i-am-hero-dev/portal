// Package mcpserver — report_status.go moves a task to review when an agent
// hands it over with report_progress state=ready_for_review (HERO-70).
//
// Before, the report was posted and the task stayed where it was (e.g. in
// todo), so the hand-over needed three more update_task calls the agent
// often forgot. Each step goes through Tasks.Update, so the workflow rules,
// dependency checks, history and events apply exactly as for update_task.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// reportReadyForReview is the report state that hands a task over.
const reportReadyForReview = "ready_for_review"

// backToWork moves a refused task to in_progress and returns the status it ended
// in. A closed one goes there in one step, whatever the transitions of the
// project say: a stop in review would be a hand-over, with its checks and reviews.
// The move holds only while the task is where t has it: a task that somebody moved
// since then, the owner by closing it, stays there. sha is the commit that was refused.
func (s *Server) backToWork(ctx context.Context, t *taskmodel.Task, sha string) (status, note string) {
	from, st := t.WorkStatus(), taskmodel.StatusInProgress
	movedSince := false
	now, err := task.UpdateCompared(ctx, s.cfg.Tasks, t.ID.Hex(), func(cur *taskmodel.Task) (*task.UpdateInput, error) {
		movedSince = cur.MovedSince(t)
		if movedSince {
			return nil, nil
		}
		return &task.UpdateInput{Status: &st, Checkoff: taskmodel.IsClosed(from), SentBackAt: sha}, nil
	})
	if err != nil {
		return from, "review saved; the task stays in " + from + ": " + err.Error()
	}
	if movedSince {
		return now.Status, "review saved; the task was moved meanwhile and stays in " + now.Status
	}
	if now.Status == taskmodel.StatusHold {
		return now.Status, "moved " + from + " → " + st + ", on hold until what it waits for is there"
	}
	return st, "moved " + from + " → " + st
}

// restoreReview puts t back in review when the ok just stored replaced the back that
// had moved it to work. The verdict stays when that fails; note says what happened.
func (s *Server) restoreReview(ctx context.Context, t *taskmodel.Task) (status, note string) {
	moved, err := (&task.ReviewRestorer{Tasks: s.cfg.Tasks, Comments: s.cfg.Comments, Heads: s.cfg.Deliveries, Backs: s.cfg.Reactions}).Restore(context.WithoutCancel(ctx), t.ID)
	switch {
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Warn("task not put back in review after an ok", zap.String("task", t.Key), zap.Error(err))
		return t.Status, "the task stays in " + t.Status + ": it could not be put back in review"
	case moved:
		return taskmodel.StatusReview, "moved in_progress → review: this ok replaces the back on the same commit"
	}
	return t.Status, ""
}

// moveToReview walks t to review by the shortest allowed path. It returns
// the status the task ended in and, when it could not get there, a note
// saying why; the report itself is already saved either way.
func (s *Server) moveToReview(ctx context.Context, t *taskmodel.Task, anyway bool) (status, note string) {
	if t.WorkStatus() == taskmodel.StatusReview || taskmodel.IsClosed(t.WorkStatus()) {
		return t.WorkStatus(), "" // already handed over, done or cancelled: leave it
	}
	wf := s.workflowOf(ctx, t)
	path := wf.PathTo(t.WorkStatus(), taskmodel.StatusReview)
	if len(path) == 0 {
		return t.WorkStatus(), fmt.Sprintf("task stays in %s: the project workflow has no way to review", t.WorkStatus())
	}
	cur := t.WorkStatus()
	for _, step := range path {
		st := step
		if _, err := s.cfg.Tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{Status: &st, HandOverUnreported: anyway, HandOverChecked: true}); err != nil {
			return cur, notMoved(cur, st, err)
		}
		cur = st
	}
	return cur, "moved " + t.WorkStatus() + " → " + strings.Join(path, " → ")
}

func (s *Server) workflowOf(ctx context.Context, t *taskmodel.Task) *taskmodel.StatusWorkflow {
	if p, err := s.cfg.Projects.GetByID(ctx, t.ProjectID.Hex()); err == nil && p.Settings.StatusWorkflow != nil {
		return p.Settings.StatusWorkflow
	}
	return taskmodel.DefaultWorkflow()
}

func notMoved(cur, to string, err error) string {
	var unrep *task.UnreportedScenariosError
	if errors.As(err, &unrep) {
		return fmt.Sprintf("task stays in %s: %s; answer them in report_progress scenarios, or report again with hand_over_anyway: true", cur, unrep.Error())
	}
	return fmt.Sprintf("task stays in %s: moving to %s failed: %v", cur, to, err)
}
