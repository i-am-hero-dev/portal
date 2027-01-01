package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/mocks"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/pkg/utc"
)

// A message is given up when it is taken back or its id is barred; one that a runner or a
// session has is kept, and so is its assignment.
func TestGiveUp_KeepsWhatSomebodyHas(t *testing.T) {
	now := utc.Now()
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	for name, c := range map[string]struct {
		recalled bool
		under    *agentmsg.Message // nil: Bar is not asked
		free     bool
	}{
		"taken back":                 {recalled: true, free: true},
		"never stored, barred":       {under: &agentmsg.Message{Barrier: true, RecalledAt: at(0)}, free: true},
		"taken back before":          {under: &agentmsg.Message{RecalledAt: at(0)}, free: true},
		"a runner writes it":         {under: &agentmsg.Message{RecalledAt: at(0), LeaseUntil: at(time.Hour)}},
		"the session has it":         {under: &agentmsg.Message{DeliveredAt: at(0)}},
		"the write may have arrived": {under: &agentmsg.Message{UncertainAt: at(0)}},
	} {
		store, id := mocks.NewStorage(t), bson.NewObjectID()
		store.EXPECT().Recall(mock.Anything, id, mock.Anything).Return(c.recalled, nil).Once()
		if c.under != nil {
			store.EXPECT().Bar(mock.Anything, id, "s1", mock.Anything).Return(c.under, nil).Once()
		}
		svc, err := service.New(service.Config{Storage: store, Tasks: mocks.NewTaskReader(t), Logger: zap.NewNop(), Clock: utc.Now})
		require.NoError(t, err, name)
		free, err := svc.GiveUp(t.Context(), id, "s1")
		require.NoError(t, err, name)
		assert.Equal(t, c.free, free, name)
	}
}
