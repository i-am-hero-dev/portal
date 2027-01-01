package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// hubTurns is the lock of the hub.
func hubTurns(t *testing.T) reaction.Turns {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { assert.NoError(t, rdb.Close()) })
	return reactionwire.NewTurns(rdb, zap.NewNop())
}

// Another path holds the turn of the task and has not written yet: this verdict waits
// for it and counts what it wrote.
func TestReviewTask_WaitsForTheTurnOfAnother(t *testing.T) {
	r := newRoundRig(t)
	turns := hubTurns(t)
	r.cfg.ReviewTurns = turns
	args := rrVerdict("back", map[string]any{"review_id": r.holds(rrSHA, "")}, rrPoint("should", "a slow page"))
	server := r.serve()
	held, write, other := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		other <- reaction.InTurn(context.Background(), turns, r.work.ID, func(context.Context) error {
			close(held)
			<-write
			r.said = append(r.said, rrBack(rrOther, "the empty name"))
			return nil
		})
	}()
	<-held
	time.AfterFunc(200*time.Millisecond, func() { close(write) })

	out := server.refused("review_task", args)

	require.NoError(t, <-other)
	assert.Contains(t, out, "from the second on only a blocker")
	assert.Empty(t, r.stored)
}

// The turn is still taken while review_task writes: no other path counts in between.
func TestReviewTask_HoldsTheTurnOverItsWrite(t *testing.T) {
	r := newRoundRig(t)
	turns := hubTurns(t)
	r.cfg.ReviewTurns = turns
	entered := make(chan int, 1)
	r.comments.CommentService.EXPECT().CreateReview(mock.Anything, r.work.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, v *taskmodel.Review) (*taskmodel.Comment, error) {
		go func() {
			assert.NoError(t, reaction.InTurn(context.Background(), turns, r.work.ID, func(context.Context) error {
				entered <- len(r.stored)
				return nil
			}))
		}()
		select {
		case <-entered:
			t.Error("another verdict got the turn before this one was stored")
			entered <- 1
		case <-time.After(200 * time.Millisecond):
		}
		c := &taskmodel.Comment{ID: bson.NewObjectID(), TaskID: r.work.ID, Review: v}
		r.stored, r.said, r.last = append(r.stored, v), append(r.said, c), c.ID
		return c, nil
	}).Once()
	r.updates(r.work, func(*task.UpdateInput) bool { return true }, nil)

	r.serve().must("review_task", rrVerdict("back", nil, rrPoint("should", "a slow page")))

	assert.Equal(t, 1, <-entered)
}

// A check run and review_task are two reviewers; the check posted again is the same one.
func TestReviewTask_AfterACheckRunThatPostsAgain(t *testing.T) {
	r := newRoundRig(t)
	turns, run := hubTurns(t), bson.NewObjectID()
	r.cfg.ReviewTurns = turns
	r.comments.CommentService.EXPECT().CreateReview(mock.Anything, r.work.ID.Hex(), mock.Anything).RunAndReturn(func(_ context.Context, _ string, v *taskmodel.Review) (*taskmodel.Comment, error) {
		c := &taskmodel.Comment{ID: run, TaskID: r.work.ID, Review: v, CreatedAt: utc.Now()}
		r.said = append(r.said, c)
		return c, nil
	}).Once()
	check := &reactionwire.Checks{Comments: r.comments.CommentService, Turns: turns, Log: zap.NewNop()}
	post := func() {
		_, err := check.CreateReview(taskmodel.WithReviewFiling(context.Background(), run), r.work.ID.Hex(), &taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine"})
		require.NoError(t, err)
	}
	post()

	out := r.serve().refused("review_task", rrVerdict("back", map[string]any{"review_id": r.holds(rrSHA, "")}, rrPoint("should", "a slow page")))
	post()

	assert.Contains(t, out, "from the second on only a blocker")
	assert.Len(t, r.said, 1)
}
