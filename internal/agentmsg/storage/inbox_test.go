//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// HERO-91 done criterion: an owner's comment on a claimed task queues one
// message for the holder, the holder's own comment does not, a status move
// out of in_progress is a pause; MCP-style delivery marks and acks them.
func TestInbox_QueueDeliverAck(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_agentmsg")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	tasks := taskstore.NewMongoStorage(ses, zap.NewNop())
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	svc, err := service.New(service.Config{Storage: store, Tasks: tasks, Logger: zap.NewNop()})
	require.NoError(t, err)

	base := tenant.Set(context.Background(), "u1")
	owner := actor.Set(base, actor.Actor{ID: "u1", Type: actor.TypeUser})
	agent := actor.Set(base, actor.Actor{ID: "tok-a", Type: actor.TypeAgent, Name: "Claude Code"})
	other := actor.Set(base, actor.Actor{ID: "tok-b", Type: actor.TypeAgent, Name: "other"})

	now := utc.Now()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "u1", Key: "HERO-91", Title: "x", Status: taskmodel.StatusInProgress, ProjectID: bson.NewObjectID()}
	require.NoError(t, tasks.Create(base, tk))
	claim := &taskmodel.Claim{ActorID: "tok-a", ActorType: "agent", ActorName: "Claude Code", OwnerID: "u1", ClaimedAt: now, ExpiresAt: now.Add(time.Hour)}
	ok, err := tasks.SetClaim(base, tk.ID, claim, now)
	require.NoError(t, err)
	require.True(t, ok)

	svc.TaskChanged(owner, task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "please also cover the hook"})
	svc.TaskChanged(agent, task.Change{TaskID: tk.ID, Kind: task.ChangeComment, Text: "my own progress note"})
	svc.TaskChanged(owner, task.Change{TaskID: tk.ID, Kind: task.ChangeStatus, From: "in_progress", To: "todo"})
	svc.TaskChanged(owner, task.Change{TaskID: tk.ID, Kind: task.ChangeAttachment, Text: "shot.png"})

	msgs, err := svc.ForCaller(agent, "", service.ViaMCP)
	require.NoError(t, err)
	require.Len(t, msgs, 3, "the holder's own comment is not echoed")
	assert.Equal(t, agentmsg.KindPause, msgs[0].Kind, "pause comes first")
	assert.Contains(t, msgs[0].Line(), "STOP")
	assert.Equal(t, agentmsg.KindComment, msgs[1].Kind)
	assert.Equal(t, "the owner", msgs[1].By)
	assert.Equal(t, agentmsg.KindAttachment, msgs[2].Kind)
	require.NotNil(t, msgs[1].DeliveredAt)

	none, err := svc.ForCaller(other, "", service.ViaMCP)
	require.NoError(t, err)
	assert.Empty(t, none, "another agent's token holds no task here")
	_, err = svc.ForCaller(other, "HERO-91", service.ViaMCP)
	require.NoError(t, err, "same person (owner id) may read after a reconnect")

	n, err := svc.AckForCaller(agent, "", []string{msgs[1].ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	left, err := svc.ForCaller(agent, "", service.ViaMCP)
	require.NoError(t, err)
	assert.Len(t, left, 2, "only the acked one is gone")
	n, err = svc.AckForCaller(agent, "", nil)
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	// Release by the owner: pause addressed to the previous holder.
	svc.TaskChanged(owner, task.Change{TaskID: tk.ID, Kind: task.ChangeRelease, Holder: claim})
	byTask, err := svc.ForTask(base, tk.ID, service.ViaHook)
	require.NoError(t, err)
	require.Len(t, byTask, 1)
	assert.Equal(t, agentmsg.KindPause, byTask[0].Kind)
	assert.Equal(t, service.ViaHook, byTask[0].DeliveredVia)

	// No claim: nothing is queued.
	free := &taskmodel.Task{ID: bson.NewObjectID(), TenantID: "u1", Key: "HERO-1", Title: "y", Status: "todo", ProjectID: tk.ProjectID}
	require.NoError(t, tasks.Create(base, free))
	svc.TaskChanged(owner, task.Change{TaskID: free.ID, Kind: task.ChangeComment, Text: "hi"})
	got, err := svc.ForTask(base, free.ID, service.ViaHook)
	require.NoError(t, err)
	assert.Empty(t, got)
}
