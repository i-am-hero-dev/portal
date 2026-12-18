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

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// reportReadyForReview is the report state that hands a task over.
const reportReadyForReview = "ready_for_review"

// moveToReview walks t to review by the shortest allowed path. It returns
// the status the task ended in and, when it could not get there, a note
// saying why; the report itself is already saved either way.
func (s *Server) moveToReview(ctx context.Context, t *taskmodel.Task, anyway bool) (status, note string) {
	if t.Status == taskmodel.StatusReview || taskmodel.IsClosed(t.Status) {
		return t.Status, "" // already handed over, done or cancelled: leave it
	}
	wf := taskmodel.DefaultWorkflow()
	if p, err := s.cfg.Projects.GetByID(ctx, t.ProjectID.Hex()); err == nil && p.Settings.StatusWorkflow != nil {
		wf = p.Settings.StatusWorkflow
	}
	path := wf.PathTo(t.Status, taskmodel.StatusReview)
	if len(path) == 0 {
		return t.Status, fmt.Sprintf("task stays in %s: the project workflow has no way to review", t.Status)
	}
	cur := t.Status
	for _, step := range path {
		st := step
		if _, err := s.cfg.Tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{Status: &st, HandOverUnreported: anyway}); err != nil {
			var unrep *task.UnreportedScenariosError
			if errors.As(err, &unrep) {
				return cur, fmt.Sprintf("task stays in %s: %s; answer them in report_progress scenarios, or report again with hand_over_anyway: true", cur, unrep.Error())
			}
			return cur, fmt.Sprintf("task stays in %s: moving to %s failed: %v", cur, st, err)
		}
		cur = st
	}
	return cur, "moved " + t.Status + " → " + strings.Join(path, " → ")
}
