package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// turnAfter is a lock that another reviewer gets first: first runs before the caller.
type turnAfter func()

func (first turnAfter) Do(ctx context.Context, _ string, work func(context.Context) error) error {
	first()
	return work(ctx)
}

// Another review is stored while this one waits for its turn: this one is the second.
func TestReviewTask_AnotherReviewStoresFirst(t *testing.T) {
	r := newRoundRig(t)
	r.cfg.ReviewTurns = turnAfter(func() { r.said = append(r.said, rrBack(rrOther, "the empty name")) })
	args := rrVerdict("back", map[string]any{"review_id": r.holds(rrSHA, "")}, rrPoint("should", "a slow page"))

	assert.Contains(t, r.serve().refused("review_task", args), "from the second on only a blocker")
	assert.Empty(t, r.stored)
}

// The back of another reviewer that names no commit stands beside a later ok with shoulds.
func TestReviewTask_AnotherBackStaysOpen(t *testing.T) {
	r := newRoundRig(t)
	r.said = []*taskmodel.Comment{rrBack("", "the empty name")}
	follow := mcpmocks.NewFollowUps(t)
	r.cfg.FollowUps = follow
	follow.EXPECT().File(mock.Anything, mock.Anything, "", mock.Anything).Return("WORK-2", nil).Once()
	r.stores()

	out := r.serve().must("review_task", rrVerdict("ok", map[string]any{"follow_ups": []map[string]any{rrPoint("should", "a slow page")}}))

	assert.Contains(t, out, "the back of another reviewer on this work stands")
	require.Len(t, r.stored, 1)
	assert.True(t, r.stored[0].Late)
}

// The answer got lost and the reviewer posts the same again: one comment, one round.
func TestReviewTask_ARetryPostsNoSecondComment(t *testing.T) {
	r := newRoundRig(t)
	r.stores()
	r.updates(r.work, func(*task.UpdateInput) bool { return true }, nil)
	server := r.serve()
	args := rrVerdict("back", nil, rrPoint("should", "a slow page")) // judged again, it would be refused
	server.must("review_task", args)
	r.updates(r.work, func(*task.UpdateInput) bool { return true }, nil)

	out := server.must("review_task", args)

	require.Len(t, r.stored, 1)
	assert.Contains(t, out, r.last.Hex())
}

// The hold of the review ends with its first post; the second one finds the same comment.
func TestReviewTask_ARetryAfterTheHoldEnded(t *testing.T) {
	r := newRoundRig(t)
	id := r.holds(rrSHA, "")
	hold := r.work.ReviewHold.ID
	r.comments.CommentService.EXPECT().CreateReview(mock.Anything, r.work.ID.Hex(), mock.Anything).RunAndReturn(func(ctx context.Context, _ string, v *taskmodel.Review) (*taskmodel.Comment, error) {
		c := &taskmodel.Comment{ID: hold, TaskID: r.work.ID, AuthorID: actor.FromContext(ctx, "").ID, Review: v}
		r.stored, r.said, r.last = append(r.stored, v), append(r.said, c), c.ID
		return c, nil
	}).Once()
	r.ends(id)
	r.handoffs.EXPECT().AnswerReview(mock.Anything, r.work.ID.Hex(), id, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
	r.namesCommit(rrSHA)
	server := r.serve()
	args := rrVerdict("ok", map[string]any{"review_id": id})
	server.must("review_task", args)
	r.work.ReviewHold = nil

	out := server.must("review_task", args)

	require.Len(t, r.stored, 1)
	assert.Contains(t, out, hold.Hex())
}

// A saved back of a hosted run has no comment yet; it stands beside the ok all the same.
func TestReviewTask_ASavedBackStaysOpen(t *testing.T) {
	r := newRoundRig(t)
	saved := reaction.Record{Verdict: &taskmodel.Review{Verdict: taskmodel.ReviewBack, DecidedAt: utc.Now(), SHA: rrSHA}, Attempts: []reaction.Attempt{{RunID: bson.NewObjectID()}}}
	records := mcpmocks.NewReactions(t)
	records.EXPECT().ByTask(mock.Anything, r.work.ID).Return([]reaction.Record{saved}, nil)
	records.EXPECT().Requests(mock.Anything, r.work.ID).Return(nil, nil).Maybe()
	records.EXPECT().Told(mock.Anything, r.work.ID, mock.Anything).Return(nil).Maybe()
	r.cfg.Reactions = records
	follow := mcpmocks.NewFollowUps(t)
	r.cfg.FollowUps = follow
	follow.EXPECT().File(mock.Anything, mock.Anything, rrSHA, mock.Anything).Return("WORK-2", nil).Once()
	id := r.holds(rrSHA, "")
	r.stores()
	r.handoffs.EXPECT().EndReview(mock.Anything, r.work.ID.Hex(), id).Return(nil).Once()

	r.serve().must("review_task", rrVerdict("ok", map[string]any{"review_id": id, "follow_ups": []map[string]any{rrPoint("should", "a slow page")}}))

	require.Len(t, r.stored, 1)
	assert.True(t, r.stored[0].Late)
}
