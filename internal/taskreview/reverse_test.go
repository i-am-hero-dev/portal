package taskreview

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func ownerCtx() context.Context {
	return actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "t1", Type: actor.TypeUser})
}

func (w *world) reverser() *Reverser {
	return &Reverser{Tasks: w, Comments: w, Store: w, Log: zap.NewNop()}
}

func TestReverse_PutsAParkedOrCancelledTaskBackToTodo(t *testing.T) {
	for _, c := range []struct{ state, status string }{
		{taskmodel.PRDReviewNotNow, taskmodel.StatusSomeday},
		{taskmodel.PRDReviewAgainst, taskmodel.StatusCancelled},
	} {
		w := newWorld()
		w.t.Status = c.status
		w.t.PRDReview = &taskmodel.PRDReview{State: c.state, Gen: "g1", Applied: true}
		require.NoError(t, w.reverser().Reverse(ownerCtx(), w.t))
		assert.Equal(t, taskmodel.StatusTodo, w.t.Status)
		assert.Equal(t, taskmodel.PRDReviewReversed, w.t.PRDReview.State)
		assert.Len(t, w.comments, 1)
	}
}

// A "partly" verdict changed nothing until it is accepted: then it can be taken back.
func TestAccept_WritesTheProposedScopeAndReverseTakesItBack(t *testing.T) {
	w := newWorld()
	w.t.Title, w.t.Description = "Render intro", "Render the intro"
	w.t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewPartly, Gen: "g1", Applied: true,
		RewriteTitle: "Cut the intro", RewriteDescription: "Cut it.", OriginalTitle: "Render intro", OriginalDescription: "Render the intro"}
	require.True(t, Acceptable(w.t))
	require.False(t, Reversible(w.t), "an unaccepted proposal has nothing to reverse")
	require.Error(t, w.reverser().Reverse(ownerCtx(), w.t))

	require.NoError(t, w.reverser().Accept(ownerCtx(), w.t))
	assert.Equal(t, "Cut the intro", w.t.Title)
	assert.Equal(t, "Cut it.", w.t.Description)
	assert.True(t, w.t.PRDReview.RewriteAccepted)
	assert.False(t, Acceptable(w.t))

	require.NoError(t, w.reverser().Reverse(ownerCtx(), w.t))
	assert.Equal(t, "Render intro", w.t.Title)
	assert.Equal(t, "Render the intro", w.t.Description)
}

// A task the owner already moved on is left where it is; the verdict is still reversed.
func TestReverse_LeavesATaskTheOwnerAlreadyMoved(t *testing.T) {
	w := newWorld()
	w.t.Status = taskmodel.StatusInProgress
	w.t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewAgainst, Gen: "g1"}
	require.NoError(t, w.reverser().Reverse(ownerCtx(), w.t))
	assert.Empty(t, w.updates)
	assert.Equal(t, taskmodel.PRDReviewReversed, w.t.PRDReview.State)
}

// Only a person decides; a pending, fitting or already reversed review has nothing to reverse.
func TestReverse_RefusesAnAgentAndAnythingWithNothingToReverse(t *testing.T) {
	w := newWorld()
	w.t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewAgainst, Gen: "g1"}
	agent := actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok", Type: actor.TypeAgent})
	require.Error(t, w.reverser().Reverse(agent, w.t))
	require.Error(t, w.reverser().Accept(agent, w.t))
	assert.Equal(t, taskmodel.PRDReviewAgainst, w.t.PRDReview.State)

	for _, state := range []string{taskmodel.PRDReviewPending, taskmodel.PRDReviewFits, taskmodel.PRDReviewReversed, taskmodel.PRDReviewUnavailable} {
		w.t.PRDReview = &taskmodel.PRDReview{State: state, Gen: "g1"}
		require.Error(t, w.reverser().Reverse(ownerCtx(), w.t), state)
	}
}

// The review changes between the owner's page load and the click: the
// compare-and-set loses, and the task is not touched at all (no status move,
// no comment).
func TestReverse_ConcurrentVerdictChangeLeavesTheTaskUntouched(t *testing.T) {
	w := newWorld()
	w.t.Status = taskmodel.StatusCancelled
	loaded := &taskmodel.Task{ID: w.t.ID, Status: taskmodel.StatusCancelled, PRDReview: &taskmodel.PRDReview{State: taskmodel.PRDReviewAgainst, Gen: "g1"}}
	// A newer run replaced the review after the page was read.
	w.t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewFits, Gen: "g2"}
	err := w.reverser().Reverse(ownerCtx(), loaded)
	require.Error(t, err)
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Empty(t, w.updates, "the task was not changed")
	assert.Empty(t, w.comments)
	assert.Equal(t, taskmodel.StatusCancelled, w.t.Status)
	assert.Equal(t, "g2", w.t.PRDReview.Gen, "the newer review is not overwritten")
}

// If the task write fails after the review was changed, the review is put back
// and the owner can try again.
func TestReverse_FailedTaskWritePutsTheVerdictBack(t *testing.T) {
	w := newWorld()
	w.t.Status = taskmodel.StatusCancelled
	w.t.PRDReview = &taskmodel.PRDReview{State: taskmodel.PRDReviewAgainst, Gen: "g1", Applied: true}
	w.updateErr = errors.New("database down")
	require.Error(t, w.reverser().Reverse(ownerCtx(), w.t))
	assert.Equal(t, taskmodel.PRDReviewAgainst, w.t.PRDReview.State, "back as it was")
	assert.Equal(t, taskmodel.StatusCancelled, w.t.Status)
	assert.Empty(t, w.comments)

	w.updateErr = nil
	require.NoError(t, w.reverser().Reverse(ownerCtx(), w.t))
	assert.Equal(t, taskmodel.StatusTodo, w.t.Status)
}
