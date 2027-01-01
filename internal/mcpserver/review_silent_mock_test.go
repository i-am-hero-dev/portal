package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/task"
)

// A commit without a verdict needs no brief for again: the review starts with the reason on its
// record and may pass the stop after silent ones. The second of two such starts finds the review of the first.
func TestStartReview_AReasonPassesTheSilentStop(t *testing.T) {
	v := newRVRig(t)
	h := rvHosted(v, false)
	var allowed []bool
	h.EXPECT().Ready(mock.Anything, mock.Anything, rvSHA).Return(nil)
	h.EXPECT().Start(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *runner.CommitReviewStart) error {
		allowed = append(allowed, runner.AllowedAfterSilence(ctx))
		return nil
	}).Once()
	v.handoffs.EXPECT().RefusingVerdict(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, nil)
	in := v.starts()
	args := rvStartArgs("Codex", "")
	args["again"], args["reason"] = true, "the cause is fixed"
	v.must("start_review", args)
	assert.Equal(t, "the cause is fixed", in.Again, "kept, so the service checks its length")
	assert.Equal(t, []bool{true}, allowed)
	assert.True(t, in.OnlyUnread, "the hold is taken only while no verdict came")

	v.handoffs.EXPECT().StartReview(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, task.ErrReviewInProgress).Once()
	v.refused("start_review", args)
	assert.Len(t, allowed, 1, "one run")
}
