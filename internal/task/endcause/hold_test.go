package endcause_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	msgmocks "iamhero.dev/internal/agentmsg/mocks"
	"iamhero.dev/internal/task/endcause"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A queued message and one a runner holds keep the task; a lease of a text step only while it
// runs; delivered, uncertain, a barrier and an end that is neither expired nor refused do not.
func TestHold_Until(t *testing.T) {
	now := utc.Now()
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	step := bson.NewObjectID()
	for name, c := range map[string]struct {
		how    string
		settle *bson.ObjectID
		msg    agentmsg.Message
		holds  bool
	}{
		"expired, queued":             {how: taskmodel.EndExpired, msg: agentmsg.Message{}, holds: true},
		"refused, queued":             {how: taskmodel.EndRefused, msg: agentmsg.Message{}, holds: true},
		"a runner writes work":        {how: taskmodel.EndExpired, msg: agentmsg.Message{LeaseUntil: at(time.Minute)}, holds: true},
		"a runner writes a text step": {how: taskmodel.EndExpired, settle: &step, msg: agentmsg.Message{LeaseUntil: at(time.Minute)}, holds: true},
		"the lease of a text is over": {how: taskmodel.EndExpired, settle: &step, msg: agentmsg.Message{LeaseUntil: at(-time.Minute)}},
		"a failed write of work":      {how: taskmodel.EndExpired, msg: agentmsg.Message{LeaseUntil: at(-time.Minute)}, holds: true},
		"delivered":                   {how: taskmodel.EndExpired, msg: agentmsg.Message{DeliveredAt: at(0)}},
		"uncertain":                   {how: taskmodel.EndRefused, msg: agentmsg.Message{UncertainAt: at(0)}},
		"taken back":                  {how: taskmodel.EndExpired, msg: agentmsg.Message{RecalledAt: at(0)}},
		"no message, barred":          {how: taskmodel.EndRefused, msg: agentmsg.Message{Barrier: true}},
	} {
		c.msg.CreatedAt = now.Add(-2 * time.Minute)
		store := msgmocks.NewStorage(t)
		id := bson.NewObjectID()
		store.EXPECT().Bar(mock.Anything, id, "s1", mock.Anything).Return(&c.msg, nil).Once()
		until, err := endcause.Hold{Messages: store}.Until(context.Background(),
			&taskmodel.AssignmentEnd{SessionID: "s1", MessageID: id.Hex(), How: c.how, Settle: c.settle})
		require.NoError(t, err, name)
		assert.Equal(t, c.holds, !until.IsZero(), name)
	}
	store := msgmocks.NewStorage(t) // asked nothing
	for _, how := range []string{taskmodel.EndClaimed, taskmodel.EndWithdrawn, taskmodel.EndDeclined, taskmodel.EndTextSettled} {
		until, err := endcause.Hold{Messages: store}.Until(context.Background(), &taskmodel.AssignmentEnd{MessageID: bson.NewObjectID().Hex(), How: how})
		require.NoError(t, err, how)
		assert.True(t, until.IsZero(), how)
	}
}

// Without the barrier the task is not free.
func TestHold_TheBarrierCannotBeStored(t *testing.T) {
	store := msgmocks.NewStorage(t)
	store.EXPECT().Bar(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, assert.AnError)
	_, err := endcause.Hold{Messages: store}.Until(context.Background(),
		&taskmodel.AssignmentEnd{MessageID: bson.NewObjectID().Hex(), How: taskmodel.EndExpired})
	require.ErrorIs(t, err, assert.AnError)
}
