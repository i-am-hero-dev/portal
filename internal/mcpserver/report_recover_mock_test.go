package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
)

// The tests sent the task back before the report noticed, and a hold may end into todo: one
// write made on the move that was seen brings it to review. A newer decision stays and a
// refusal is told.
func TestReport_ALateRecovery(t *testing.T) {
	back := taskmodel.StatusChange{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: testtrain.ActorID}
	unheld := taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusTodo, Reason: taskmodel.NobodyHoldsIt}
	again := taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedBy: "u1"}
	cancel := taskmodel.StatusChange{From: taskmodel.StatusTodo, To: taskmodel.StatusCancelled, ChangedBy: "u1"}
	for name, tc := range map[string]struct {
		seen, meanwhile []taskmodel.StatusChange // before the read, and before the first write
		refusal         error
		writes          int
		says            string
	}{
		"recovered":                  {seen: []taskmodel.StatusChange{back, unheld}, writes: 1, says: `"status":"review"`},
		"the hold ends before it":    {seen: []taskmodel.StatusChange{back}, meanwhile: []taskmodel.StatusChange{unheld}, writes: 2, says: `"status":"review"`},
		"cancelled before it":        {seen: []taskmodel.StatusChange{back, unheld}, meanwhile: []taskmodel.StatusChange{cancel}, writes: 1, says: `"status":"cancelled"`},
		"handed over and back again": {seen: []taskmodel.StatusChange{back}, meanwhile: []taskmodel.StatusChange{again, back}, writes: 1, says: `"status":"in_progress"`},
		"the write is refused":       {seen: []taskmodel.StatusChange{back, unheld}, refusal: &task.UnreportedScenariosError{IDs: []string{"S1"}}, writes: 1, says: "task stays in todo"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.work.Status = taskmodel.StatusReview
			r.noBack()
			happen := func(moves []taskmodel.StatusChange) {
				for _, m := range moves {
					r.work.Status, r.work.StatusHistory = m.To, append(r.work.StatusHistory, m)
				}
			}
			r.comments.CommentService.EXPECT().CreateReport(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(&taskmodel.Comment{}, nil).Once()
			r.tasks.HandOvers.EXPECT().HandedOver(mock.Anything, r.work.ID).RunAndReturn(func(context.Context, bson.ObjectID) error {
				happen(tc.seen)
				return nil
			}).Once()
			wrote := 0
			r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(func(in *task.UpdateInput) bool {
				return *in.Status == taskmodel.StatusReview && in.FromWorkStatus && in.ByPath && in.HandOverChecked && !in.HandOverUnreported && in.From != nil
			})).RunAndReturn(func(context.Context, string, *task.UpdateInput) (*taskmodel.Task, error) {
				if wrote++; wrote == 1 && tc.meanwhile != nil {
					happen(tc.meanwhile)
					return nil, task.ErrTaskChanged
				}
				if tc.refusal != nil {
					return nil, tc.refusal
				}
				happen([]taskmodel.StatusChange{{From: r.work.Status, To: taskmodel.StatusReview}})
				return r.work, nil
			}).Times(tc.writes)
			text := r.serve().must("report_progress", map[string]any{"task_key": "WORK-1", "summary": "fixed", "state": "ready_for_review"})
			assert.Contains(t, text, tc.says)
		})
	}
}
