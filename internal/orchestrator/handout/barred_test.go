package handout_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// The id was barred between the last look and the store: the store fails, nothing arrives and
// the assignment is not taken for sent.
func TestHands_Send_TheIDWasBarred(t *testing.T) {
	r := newRig(t)
	a := r.assigned()
	r.messages.EXPECT().SendToSessionOnce(mock.Anything, mock.Anything, "one", mock.Anything, "iamhero").Return(nil, assert.AnError)
	r.stored.EXPECT().FindMessage(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) (*agentmsg.Message, error) {
		now := utc.Now()
		return &agentmsg.Message{ID: id, Barrier: true, RecalledAt: &now}, nil
	})
	r.cancels(func() *taskmodel.Assignment { return a })
	require.ErrorIs(t, r.hands.Send(r.ctx, r.unsent()), orchestrator.ErrTakenMeanwhile)
}

// A send that was refused while a runner holds the message keeps the assignment.
func TestHands_Send_ARunnerHasIt(t *testing.T) {
	r := newRig(t)
	r.assigned()
	r.messages.EXPECT().SendToSessionOnce(mock.Anything, mock.Anything, "one", mock.Anything, "iamhero").Return(nil, errx.Conflict("no channel"))
	r.stored.EXPECT().FindMessage(mock.Anything, mock.Anything).Return(nil, errx.NotFound("none"))
	r.messages.EXPECT().GiveUp(mock.Anything, mock.MatchedBy(func(id bson.ObjectID) bool { return id.Hex() == r.task.Assignment.MessageID }), "one").Return(false, nil).Once()
	require.ErrorIs(t, r.hands.Send(r.ctx, r.unsent()), orchestrator.ErrNotReached) // and CancelAssignment is not called
}
