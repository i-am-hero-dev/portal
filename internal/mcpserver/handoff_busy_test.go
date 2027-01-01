package mcpserver_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// atWork answers which sessions are busy and keeps what it was asked.
func atWork(t *testing.T, busy map[string]bool, err error, calls *int, asked *[]bson.ObjectID) *mocks.Orchestrators {
	m := mocks.NewOrchestrators(t)
	m.EXPECT().AtWork(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ []string, handed []bson.ObjectID) (map[string]bool, error) {
		*calls, *asked = *calls+1, handed
		return busy, err
	}).Maybe()
	return m
}

func TestMarkBusy(t *testing.T) {
	handed := func(session string, left time.Duration) *taskmodel.Task {
		return &taskmodel.Task{ID: bson.NewObjectID(), Assignment: &taskmodel.Assignment{SessionID: session, ExpiresAt: utc.Now().Add(left)}}
	}
	tasks := []*taskmodel.Task{handed("one", time.Hour), {ID: bson.NewObjectID()}, handed("two", time.Hour), handed("one", -time.Hour)}
	views := func() (out []mcpserver.InFlightView) {
		for _, k := range tasks {
			out = append(out, mcpserver.InFlightViewOf(k))
		}
		return out
	}
	var calls int
	var asked []bson.ObjectID
	bare := func() *mcpserver.Server { return mcpserver.Bare(&mcpserver.Config{}) }
	who := atWork(t, map[string]bool{"one": true}, nil, &calls, &asked)
	got := views()
	require.NoError(t, mcpserver.MarkBusy(bare().SetOrchestrators(who), context.Background(), tasks, got))
	assert.True(t, got[0].Assignment.SessionBusy)
	assert.False(t, got[2].Assignment.SessionBusy)
	assert.False(t, got[3].Assignment.SessionBusy, "ran out")
	assert.Equal(t, 1, calls, "one read for all")
	assert.Equal(t, []bson.ObjectID{tasks[0].ID, tasks[2].ID}, asked)

	require.Error(t, mcpserver.MarkBusy(bare().SetOrchestrators(atWork(t, nil, errors.New("down"), &calls, &asked)), context.Background(), tasks, got))
	require.NoError(t, mcpserver.MarkBusy(bare(), context.Background(), tasks, views()), "no orchestrators on this hub")
	calls = 0
	require.NoError(t, mcpserver.MarkBusy(bare().SetOrchestrators(who), context.Background(), nil, nil))
	assert.Zero(t, calls)
}
