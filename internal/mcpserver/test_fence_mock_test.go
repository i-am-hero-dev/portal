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

// A task that was in review when it was reported goes back there when the failed tests of
// the hand-over before moved it until this one was noted; a move by anybody else stays.
func TestMCP_ReportWhileTheTestsSendItBack(t *testing.T) {
	for by, movedBack := range map[string]bool{testtrain.ActorID: true, "u1": false} {
		t.Run(by, func(t *testing.T) {
			r := newRig(t)
			r.work.Status = taskmodel.StatusReview
			r.noBack()
			r.comments.CommentService.EXPECT().CreateReport(mock.Anything, r.work.ID.Hex(), mock.Anything).Return(&taskmodel.Comment{}, nil).Once()
			r.tasks.HandOvers.EXPECT().HandedOver(mock.Anything, r.work.ID).RunAndReturn(func(context.Context, bson.ObjectID) error {
				r.work.Status = taskmodel.StatusInProgress
				r.work.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: by}}
				return nil
			}).Once()
			if movedBack {
				toReview := func(in *task.UpdateInput) bool { return in.Status != nil && *in.Status == taskmodel.StatusReview }
				r.updates(r.work, toReview, func() { r.work.Status = taskmodel.StatusReview })
			}
			text := r.serve().must("report_progress", map[string]any{"task_key": "WORK-1", "summary": "fixed", "state": "ready_for_review"})
			assert.Contains(t, text, `"status":"review"`)
			assert.Equal(t, movedBack, r.work.Status == taskmodel.StatusReview)
		})
	}
}
