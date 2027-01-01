package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// storedHandoffs is the service over a storage that reads DEMO-1 as k is at the time.
func storedHandoffs(t *testing.T, k *taskmodel.Task) (*HandoffService, *taskmocks.HandoffStorage) {
	t.Helper()
	store := taskmocks.NewHandoffStorage(t)
	store.EXPECT().FindByID(mock.Anything, k.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		c := *k
		return &c, nil
	}).Maybe()
	return NewHandoffService(store, nil, &mockPublisher{}, nil, zap.NewNop()), store
}

// The storage refuses an assignment without saying why: the service names the holder, the
// claimer or the end of the task.
func TestHandoffService_WhyNotAssigned(t *testing.T) {
	now := utc.Now()
	for name, tc := range map[string]struct {
		change func(k *taskmodel.Task)
		want   error
		says   string
	}{
		"assigned": {func(k *taskmodel.Task) {
			k.Assignment = &taskmodel.Assignment{SessionID: "s-codex", SessionName: "codex executor", AssignedAt: now, ExpiresAt: now.Add(time.Hour)}
		}, task.ErrAlreadyAssigned, `session s-codex "codex executor"`},
		"claimed": {func(k *taskmodel.Task) {
			k.Claim = &taskmodel.Claim{ActorID: "tok-work", ActorType: "agent", ActorName: "work agent", ExpiresAt: now.Add(time.Hour)}
		}, task.ErrTaskClaimed, "work agent"},
		"closed":  {func(k *taskmodel.Task) { k.Status = taskmodel.StatusDone }, task.ErrHandoffClosed, ""},
		"changed": {func(*taskmodel.Task) {}, task.ErrHandoffChanged, ""},
	} {
		t.Run(name, func(t *testing.T) {
			k := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: taskmodel.StatusTodo}
			svc, store := storedHandoffs(t, k)
			store.EXPECT().SetAssignment(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				RunAndReturn(func(context.Context, *taskmodel.Task, *taskmodel.Assignment, *task.AssignWhen, time.Time) (bool, error) {
					tc.change(k)
					return false, nil
				}).Once()
			_, err := svc.Assign(testCtx(), k.ID.Hex(), task.AssignInput{SessionID: " s1 "})
			require.ErrorIs(t, err, tc.want)
			assert.ErrorContains(t, err, tc.says)
		})
	}
}

// A session gives back only its own assignment, and a withdrawal ends only the one that was
// checked: one that changed since, or that was seen since, stays.
func TestHandoffService_UnassignAndWithdraw(t *testing.T) {
	held := &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1", ExpiresAt: utc.Now().Add(time.Hour)}
	k := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Assignment: held}
	svc, store := storedHandoffs(t, k)

	err := svc.Unassign(testCtx(), k, "s-other", nil)
	require.ErrorIs(t, err, task.ErrNotAssignedTo)
	assert.ErrorContains(t, err, "waits for session s1")
	require.ErrorIs(t, svc.Withdraw(testCtx(), &taskmodel.Task{ID: k.ID, Key: "DEMO-1"}, "s1"), task.ErrNotAssignedTo, "none when it was checked")

	store.EXPECT().ClearAssignment(mock.Anything, k.ID, held, taskmodel.EndWithdrawn, mock.Anything).Return(false, nil).Once()
	require.ErrorIs(t, svc.Withdraw(testCtx(), k, "s1"), task.ErrHandoffChanged)
	store.EXPECT().ClearAssignment(mock.Anything, k.ID, held, taskmodel.EndWithdrawn, mock.Anything).Return(true, nil).Once()
	require.NoError(t, svc.Withdraw(testCtx(), k, "s1"))
	store.EXPECT().RefuseAssignment(mock.Anything, k.ID, held.ID, (*bson.ObjectID)(nil), mock.Anything).Return(true, nil).Once()
	require.NoError(t, svc.Unassign(testCtx(), k, "s1", nil))
}

// Another assignment of the same session replaced the one the caller read: the refusal and
// its comment are written for the one that was read, which the storage no longer finds.
func TestHandoffService_ALateRefusalKeepsTheNewerAssignment(t *testing.T) {
	read := &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1"}
	id, comment := bson.NewObjectID(), bson.NewObjectID()
	now := &taskmodel.Task{ID: id, Key: "DEMO-1", Assignment: &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "s1"}}
	svc, store := storedHandoffs(t, now)
	store.EXPECT().RefuseAssignment(mock.Anything, id, read.ID, &comment, mock.Anything).Return(false, nil).Once()

	err := svc.Unassign(testCtx(), &taskmodel.Task{ID: id, Key: "DEMO-1", Assignment: read}, "s1", &comment)
	require.ErrorIs(t, err, task.ErrHandoffChanged)
}

// One review per task, named with who reads which commit; only a full commit id starts one.
func TestHandoffService_OneReviewAtATime(t *testing.T) {
	now, sha := utc.Now(), strings.Repeat("a1b2c3d4", 5)
	k := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ReviewHold: &taskmodel.ReviewHold{
		ID: bson.NewObjectID(), SHA: sha, Reviewer: "Codex", StartedAt: now, ExpiresAt: now.Add(time.Hour),
	}}
	svc, store := storedHandoffs(t, k)

	_, err := svc.StartReview(testCtx(), k.ID.Hex(), &task.ReviewStartInput{SHA: strings.Repeat("b", 40), Reviewer: "Opus"})
	require.ErrorIs(t, err, task.ErrReviewInProgress)
	assert.ErrorContains(t, err, "Codex reads a1b2c3d4")
	_, err = svc.StartReview(testCtx(), k.ID.Hex(), &task.ReviewStartInput{SHA: "main", Reviewer: "Opus"})
	require.ErrorContains(t, err, "sha must be the full commit id")

	// A verdict or an end that names an earlier review leaves the current one.
	old := bson.NewObjectID().Hex()
	for _, end := range []error{svc.EndReview(testCtx(), k.ID.Hex(), old), svc.AnswerReview(testCtx(), k.ID.Hex(), old, bson.NewObjectID())} {
		require.ErrorIs(t, end, task.ErrReviewNotCurrent)
		assert.ErrorContains(t, end, k.ReviewHold.ID.Hex())
	}
	// The one that answers it is kept with its commit.
	verdict := bson.NewObjectID()
	store.EXPECT().ClearReviewHold(mock.Anything, k.ID, k.ReviewHold.ID, &taskmodel.VerdictCommit{ReviewID: k.ReviewHold.ID, CommentID: verdict, SHA: sha}).Return(true, nil).Once()
	require.NoError(t, svc.AnswerReview(testCtx(), k.ID.Hex(), k.ReviewHold.ID.Hex(), verdict))
}
