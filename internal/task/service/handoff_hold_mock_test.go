package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

type holdRig struct {
	s     *HandoffService
	store *taskmocks.HandoffStorage
	hold  *taskmocks.MessageHold
	k     *taskmodel.Task
}

// newHoldRig has DEMO-1 with an assignment that ran out a minute ago.
func newHoldRig(t *testing.T) *holdRig {
	t.Helper()
	now := utc.Now()
	r := &holdRig{store: taskmocks.NewHandoffStorage(t), hold: taskmocks.NewMessageHold(t)}
	r.k = &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: taskmodel.StatusTodo, Assignment: &taskmodel.Assignment{
		ID: bson.NewObjectID(), SessionID: "s1", MessageID: bson.NewObjectID().Hex(), AssignedAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(-time.Minute),
	}}
	r.store.EXPECT().FindByID(mock.Anything, r.k.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		c := *r.k
		return &c, nil
	}).Maybe()
	pub := eventmocks.NewPublisher(t)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	r.s = NewHandoffService(r.store, nil, pub, r.hold, zap.NewNop())
	return r
}

// While the message can arrive nothing is recorded, and a withdrawal by a run is refused too.
func TestAssign_HeldWhileTheMessageCanArrive(t *testing.T) {
	r := newHoldRig(t)
	until := utc.Now().Add(time.Hour)
	r.hold.EXPECT().Until(mock.Anything, mock.MatchedBy(func(e *taskmodel.AssignmentEnd) bool { return e.How == taskmodel.EndExpired })).Return(until, nil)
	_, err := r.s.Assign(testCtx(), r.k.ID.Hex(), task.AssignInput{SessionID: "s2"})
	require.ErrorIs(t, err, task.ErrMessagePending)
	assert.ErrorContains(t, err, "session s1")
	assert.ErrorContains(t, err, "ran out")
	assert.ErrorContains(t, err, until.UTC().Format(time.RFC3339))
	require.ErrorIs(t, r.s.Withdraw(testCtx(), r.k, "s1"), task.ErrMessagePending)
}

// A claimed task is refused with its holder, whatever the message of an earlier end does.
func TestAssign_TheHolderIsNamedFirst(t *testing.T) {
	r := newHoldRig(t)
	r.k.Claim = &taskmodel.Claim{ActorID: "tok", ActorType: "agent", ActorName: "codex", ExpiresAt: utc.Now().Add(time.Hour)}
	r.store.EXPECT().SetAssignment(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Once()
	_, err := r.s.Assign(testCtx(), r.k.ID.Hex(), task.AssignInput{SessionID: "s2"})
	require.ErrorIs(t, err, task.ErrTaskClaimed)
}

// The records changed between the check and the write: the new end is judged.
func TestAssign_ChecksAgainWhenTheEndChanged(t *testing.T) {
	r := newHoldRig(t)
	r.hold.EXPECT().Until(mock.Anything, mock.Anything).Return(time.Time{}, nil).Once()
	r.store.EXPECT().SetAssignment(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, *taskmodel.Task, *taskmodel.Assignment, *task.AssignWhen, time.Time) (bool, error) {
			r.k.Assignment = nil
			r.k.LastAssignmentEnd = &taskmodel.AssignmentEnd{ID: bson.NewObjectID(), SessionID: "s3", How: taskmodel.EndRefused}
			return false, nil
		}).Once()
	r.hold.EXPECT().Until(mock.Anything, mock.MatchedBy(func(e *taskmodel.AssignmentEnd) bool { return e.SessionID == "s3" })).Return(utc.Now().Add(time.Hour), nil).Once()
	_, err := r.s.Assign(testCtx(), r.k.ID.Hex(), task.AssignInput{SessionID: "s2"})
	require.ErrorIs(t, err, task.ErrMessagePending)
	assert.ErrorContains(t, err, "was refused")
}

// One that runs out during its withdrawal is judged as expired.
func TestWithdraw_ItRanOutMeanwhile(t *testing.T) {
	r := newHoldRig(t)
	r.k.Assignment.ExpiresAt = utc.Now().Add(time.Hour)
	read := *r.k
	held := *r.k.Assignment
	read.Assignment = &held
	r.store.EXPECT().ClearAssignment(mock.Anything, r.k.ID, read.Assignment, taskmodel.EndWithdrawn, mock.Anything).
		RunAndReturn(func(context.Context, bson.ObjectID, *taskmodel.Assignment, string, time.Time) (bool, error) {
			ran := held
			ran.ExpiresAt = utc.Now().Add(-time.Second)
			r.k.Assignment = &ran
			return false, nil
		}).Once()
	r.hold.EXPECT().Until(mock.Anything, mock.Anything).Return(utc.Now().Add(time.Hour), nil).Once()
	require.ErrorIs(t, r.s.Withdraw(testCtx(), &read, "s1"), task.ErrMessagePending)
}
