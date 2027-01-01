package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A report that hands over the commit of the newest back stores nothing and moves nothing.
func TestMCP_ReportProgress_TheBackedHeadIsRefused(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusInProgress
	back := &taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: "a1b2c3d4"}}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return([]*taskmodel.Comment{back}, nil).Once()
	r.tasks.Service.EXPECT().DescriptionHistory(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Once()
	text := r.serve().refused("report_progress", handOverArgs(map[string]any{"commits": []map[string]any{{"sha": "a1b2c3d4"}}}))
	assert.Contains(t, text, "the back of a1b2c3d4 is not fixed: push the fix first")
}

// With an open pull request the head GitHub has decides: an older commit answers no back.
func TestMCP_ReportProgress_AnAncestorIsNoFix(t *testing.T) {
	r := newRig(t)
	r.work.Status = taskmodel.StatusInProgress
	back := &taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: "a1b2c3d4"}}
	r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return([]*taskmodel.Comment{back}, nil).Once()
	r.tasks.Service.EXPECT().DescriptionHistory(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Once()
	pulls := mocks.NewPullRequests(t)
	pulls.EXPECT().HeadsNow(mock.Anything, r.work).Return(taskmodel.PullHeads{Last: []string{"a1b2c3d4"}}, nil).Once()
	r.serve(func(s *mcpserver.Server) { s.WithPullRequests(pulls) })
	text := r.refused("report_progress", handOverArgs(map[string]any{"commits": []map[string]any{{"sha": "0f0f0f0f"}}}))
	assert.Contains(t, text, "the back of a1b2c3d4 is not fixed: push the fix first")
}
