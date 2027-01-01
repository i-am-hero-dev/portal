//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/agentmsg/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The notice of a released claim is for the old holder's session alone: not for the
// task it was about, not for another session, and it is stored once.
func TestClaimReleased_OnlyTheOldHolderReadsIt(t *testing.T) {
	ses, owner := dockermongo.PackageDatabase(t), "tenant-"+bson.NewObjectID().Hex()
	log := zap.NewNop()
	sessions := eventstore.NewMongoStorage(ses)
	svc, err := service.New(service.Config{Storage: storage.New(ses), Tasks: taskstore.NewMongoStorage(ses, log), Logger: log, Sessions: sessions, Intervals: sessions})
	require.NoError(t, err)
	ctx := actor.WithOwner(tenant.Set(t.Context(), owner), "bob")
	tasks := taskstore.NewMongoStorage(ses, log)
	k := &taskmodel.Task{TenantID: owner, ProjectID: bson.NewObjectID(), Key: "DEMO-21", Title: "Do it", Status: "todo"}
	require.NoError(t, tasks.Create(ctx, k))
	id := bson.NewObjectID()
	require.NoError(t, svc.ClaimReleased(ctx, id, "old", "your claim on DEMO-21 was released"))
	require.NoError(t, svc.ClaimReleased(ctx, id, "old", "your claim on DEMO-21 was released"))

	ofTask, err := svc.ForHook(ctx, k.ID)
	require.NoError(t, err)
	assert.Empty(t, ofTask)
	others, err := svc.ForSession(ctx, "new", service.ViaHook)
	require.NoError(t, err)
	assert.Empty(t, others)
	other, err := svc.ForSession(actor.WithOwner(ctx, "alice"), "old", service.ViaHook)
	require.NoError(t, err)
	assert.Empty(t, other, "alice does not read what is for bob")
	got, err := svc.ForSession(ctx, "old", service.ViaHook)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Contains(t, got[0].Line(), "your claim on DEMO-21 was released")
}
