//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A session holds two tasks and releases one: a comment on the other still
// reaches it with its next event.
func TestComment_ReachesTheSessionOnTheTaskItStillHolds(t *testing.T) {
	ses, owner, log := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex(), zap.NewNop()
	sessions, tasks := eventstore.NewMongoStorage(ses), taskstore.NewMongoStorage(ses, log)
	inbox, err := service.New(service.Config{Storage: storage.New(ses), Tasks: tasks, Logger: log, Sessions: sessions, Intervals: sessions})
	require.NoError(t, err)
	keys := eventmocks.NewTaskResolver(t)
	keys.EXPECT().GetByKey(mock.Anything, mock.Anything).RunAndReturn(tasks.FindByKey)
	events, err := eventsvc.New(eventsvc.Config{Storage: sessions, Intervals: sessions, Tasks: keys, Claims: tasksvc.NewSearchQueryService(tasks), Logger: log})
	require.NoError(t, err)
	ctx := tenant.Set(t.Context(), owner)
	hook := func(tool, key string) {
		_, err := events.Ingest(ctx, &agentevent.IngestInput{Machine: "mac", Payload: map[string]any{
			"session_id": "s1", "hook_event_name": "PostToolUse", "tool_name": tool, "tool_input": map[string]any{"task_key": key},
		}})
		require.NoError(t, err)
	}
	var held []*taskmodel.Task
	for i, key := range []string{"DEMO-31", "DEMO-32"} {
		at := utc.Now().Add(time.Duration(i-2) * time.Minute)
		k := &taskmodel.Task{TenantID: owner, ProjectID: bson.NewObjectID(), Key: key, Title: "Do it", Status: "in_progress",
			Claim: &taskmodel.Claim{ActorID: "tok#s1", ActorType: "agent", OwnerID: owner, ClaimedAt: at, ExpiresAt: at.Add(time.Hour)}}
		require.NoError(t, tasks.Create(ctx, k))
		hook(eventmodel.ToolClaimTask, key)
		held = append(held, k)
	}
	require.NoError(t, tasks.ClearClaim(ctx, held[1].ID, "tok#s1", owner, false))
	hook(eventmodel.ToolReleaseTask, "DEMO-32")
	hook("Bash", "")

	inbox.TaskChanged(actor.Set(ctx, actor.Actor{ID: owner, Type: actor.TypeUser}), task.Change{TaskID: held[0].ID, Kind: task.ChangeComment, Text: "use the new list"})
	row, err := sessions.FindSession(ctx, "s1")
	require.NoError(t, err)
	require.Equal(t, "DEMO-31", row.TaskKey)
	got, err := inbox.ForHook(ctx, *row.TaskID)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Line(), "use the new list")
}
