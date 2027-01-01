//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	roommocks "iamhero.dev/internal/room/mocks"
	roommodel "iamhero.dev/internal/room/model"
	roomsvc "iamhero.dev/internal/room/service"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// The room service of the waiter has no members and no project list.
func TestRoom_RequestIsALineInTheTasksRoom(t *testing.T) {
	store, tasks := roommocks.NewStorage(t), taskmocks.NewService(t)
	tasks.EXPECT().GetByKey(mock.Anything, "DEMO-1").Return(&taskmodel.Task{Key: "DEMO-1"}, nil).Once()
	store.EXPECT().Insert(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, l *roommodel.Line) error {
		assert.Equal(t, "alice", l.TenantID)
		assert.Equal(t, "DEMO-1", l.Room)
		assert.Equal(t, roommodel.KindRequest, l.Kind)
		assert.Equal(t, "iamhero", l.Author)
		assert.Equal(t, "asked for a verdict", l.Text)
		return nil
	}).Once()
	svc, err := roomsvc.New(roomsvc.Config{Storage: store, Resolver: roomsvc.ProjectTaskResolver{Tasks: tasks}})
	require.NoError(t, err)
	require.NoError(t, Room{Rooms: svc}.Request(tenant.Set(t.Context(), "alice"), "DEMO-1", "asked for a verdict"))
}
