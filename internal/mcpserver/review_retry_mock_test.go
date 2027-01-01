package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// The answer to an asked review got lost after its comment was stored: the same post again
// stores nothing and settles what the record may still lack.
func TestReviewTask_ARetryOfAnAskedReview(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	rec, id := v.rvRecord(tasktier.HoldsNone)
	rs := v.asked(rec)
	rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvAccept(false)).Once()
	rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
	rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(reaction.ErrNotWaiting).Once()
	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).
		RunAndReturn(func(ctx context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
			v.stored.review, v.stored.id = r, taskmodel.FilingID(ctx)
			v.said = append(v.said, &taskmodel.Comment{ID: v.stored.id, Type: taskmodel.CommentReview, Review: r})
			return v.said[len(v.said)-1], nil
		}).Once()
	v.leaves(rec, false)
	args := v.verdict(id, "back")
	args["session_id"] = rvCodex
	server := v.serve()
	server.must("review_task", args)

	out := server.must("review_task", args)

	assert.Contains(t, out, "was stored already")
	assert.Equal(t, id, v.stored.id.Hex(), "the comment has the id of its run")
}

// The first post stored its comment and stopped before the record was settled: the next one
// settles it and does the rest.
func TestReviewTask_ARetryFinishesAHalfStoredAnswer(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	rec, id := v.rvRecord(tasktier.HoldsNone)
	rs := v.asked(rec)
	rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvAccept(false)).Once()
	rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(errors.New("the hub restarts")).Once()
	rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).
		RunAndReturn(func(ctx context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
			v.stored.review, v.stored.id = r, taskmodel.FilingID(ctx)
			v.said = append(v.said, &taskmodel.Comment{ID: v.stored.id, Type: taskmodel.CommentReview, Review: r})
			return v.said[len(v.said)-1], nil
		}).Once()
	v.leaves(rec, false)
	args := v.verdict(id, "back")
	args["session_id"] = rvCodex
	server := v.serve()
	server.refused("review_task", args)

	server.must("review_task", args)
}

// The same post of an answer that an older hub stored, after its commit was replaced: its
// follow-ups stay on the comment for the sweep, since that hub may have accepted it.
func TestReviewTask_ARetryKeepsTheWorkOfAnOldAnswer(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	v.cfg.FollowUps = mocks.NewFollowUps(t) // nothing may be filed
	rec, id := v.rvRecord(tasktier.HoldsNone)
	rs := v.asked(rec)
	rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvAccept(false)).Once()
	rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(errors.New("the hub restarts")).Once()
	rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(reaction.ErrReplaced).Once()
	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).
		RunAndReturn(func(ctx context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
			v.stored.review, v.stored.id = r, taskmodel.FilingID(ctx)
			v.said = append(v.said, &taskmodel.Comment{ID: v.stored.id, Type: taskmodel.CommentReview, Review: r})
			return v.said[len(v.said)-1], nil
		}).Once()
	args := v.verdict(id, "back")
	args["session_id"], args["follow_ups"] = rvCodex, rvFinding("should", "a second case")
	server := v.serve()
	server.refused("review_task", args)
	v.stored.review.UnfiledOf.RecordTakes = false // as the older hub wrote it

	// No mark of the follow-ups is written: a write of one would fail the mock.
	assert.Contains(t, server.must("review_task", args), "was stored already")
}
