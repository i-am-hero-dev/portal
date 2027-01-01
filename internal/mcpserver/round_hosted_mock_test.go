package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/runner"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// A hosted review is asked for only when a session can do it: the refusal of the runner,
// such as the limit of backs of a day, records and starts nothing.
func TestStartReview_HostedAsksFirstWhetherItMay(t *testing.T) {
	r := newRoundRig(t)
	h := mcpmocks.NewHostedReviews(t)
	h.EXPECT().Ready(mock.Anything, mock.Anything, rrSHA).Return(errx.Conflict("Codex sent WORK-1 back 4 times in the last 24 hours")).Once()
	r.serve(r.hosted(h))
	assert.Contains(t, r.refused("start_review", rrStart(rrSHA, "Codex", nil)), "4 times in the last 24 hours")

	var in *task.ReviewStartInput
	var started []*runner.CommitReviewStart
	h.EXPECT().Ready(mock.Anything, mock.Anything, rrSHA).Return(nil).Once()
	h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(rrStarted(&started)).Once()
	r.starts(&in)
	assert.Contains(t, r.must("start_review", rrStart(rrSHA, "Codex", map[string]any{"brief": " answer S3 "})), "send no message")
	require.Len(t, started, 1)
	assert.Equal(t, rrSHA, started[0].SHA)
	assert.Equal(t, "answer S3", started[0].Brief)
	assert.Equal(t, runnermodel.CommitReviewer(started[0].RunID), in.SessionID)
}

// The way out that the refusal of the limit names: a hosted Codex answers the decision
// comment, whatever review goes on, and nothing on the task changes.
func TestStartReview_ADecisionIsAnsweredByAHostedSession(t *testing.T) {
	r := newRoundRig(t)
	h := mcpmocks.NewHostedReviews(t)
	ask := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, Body: "Accept it with follow-ups, or keep going?"}
	r.said = []*taskmodel.Comment{ask}
	var started []*runner.CommitReviewStart
	h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(rrStarted(&started)).Once()
	r.serve(r.hosted(h))
	r.must("start_review", map[string]any{"task_key": "WORK-1", "kind": "decision", "comment_id": ask.ID.Hex(), "reviewer": "Codex"})
	require.Len(t, started, 1)
	assert.Same(t, ask, started[0].Decision)
	assert.Empty(t, started[0].SHA)
}
