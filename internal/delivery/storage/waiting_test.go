//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func openStore(t *testing.T) *storage.Mongo {
	t.Helper()
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_waiting")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	return store
}

func TestWaitingAutoMerges(t *testing.T) {
	store := openStore(t)
	proj, why := bson.NewObjectID(), "waiting for the (tier) file"
	save := func(tenantID, key string, project bson.ObjectID, outcome, reason string) {
		t.Helper()
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: project}
		d.SetAutoMerge(&model.AutoMerge{Repo: "acme/app", Number: 1, SHA: key, Outcome: outcome, Reason: reason})
		require.NoError(t, store.Save(tenant.Set(context.Background(), tenantID), d))
	}
	save("u1", "A-1", proj, model.AutoMergeWaiting, why+": pushed abc")
	save("u1", "A-2", proj, model.AutoMergeMerged, why)
	save("u1", "B-1", bson.NewObjectID(), model.AutoMergeWaiting, why)
	save("u2", "C-1", proj, model.AutoMergeWaiting, why)
	mixed := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "A-3", ProjectID: proj}
	mixed.SetAutoMerge(&model.AutoMerge{Repo: "acme/app", Number: 1, SHA: "x", Outcome: model.AutoMergeMerged, Reason: why})
	mixed.SetAutoMerge(&model.AutoMerge{Repo: "acme/app", Number: 2, SHA: "y", Outcome: model.AutoMergeWaiting, Reason: "another PR"})
	require.NoError(t, store.Save(tenant.Set(context.Background(), "u1"), mixed))
	// More newer records than any page has, waiting for something else and for the same.
	for i := range 201 {
		save("u1", fmt.Sprintf("O-%d", i), proj, model.AutoMergeWaiting, "another PR")
		save("u1", fmt.Sprintf("S-%d", i), proj, model.AutoMergeWaiting, why)
	}

	got, err := store.WaitingAutoMerges(tenant.Set(context.Background(), "u1"), proj, why)
	require.NoError(t, err)
	require.Len(t, got, 1+201)
	assert.Equal(t, "A-1", got[0].AutoMerges[0].SHA, "the oldest is not pushed out by newer ones")
	assert.False(t, got[0].TaskID.IsZero())
	for i := range got {
		assert.Contains(t, got[i].AutoMerges[0].Reason, why)
	}
	_, err = store.WaitingAutoMerges(context.Background(), proj, why)
	require.Error(t, err, "no tenant, no records")
}

func TestMongo_WithOpenPRs(t *testing.T) {
	store := openStore(t)
	proj, alice := bson.NewObjectID(), tenant.Set(context.Background(), "alice")
	save := func(ctx context.Context, key string, project bson.ObjectID, states ...string) {
		t.Helper()
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: project}
		for i, state := range states {
			d.PRs = append(d.PRs, model.PR{Repo: "acme/app", Number: i + 1, State: state, HeadSHA: key, Branch: "hero/" + key})
		}
		require.NoError(t, store.Save(ctx, d))
	}
	save(alice, "DEMO-1", proj, model.PRMerged, model.PROpen)
	save(alice, "DEMO-2", proj, model.PRMerged)
	save(alice, "DEMO-3", proj)
	save(alice, "OTHER-1", bson.NewObjectID(), model.PROpen)
	save(tenant.Set(context.Background(), "bob"), "DEMO-1", proj, model.PROpen)
	save(alice, "DEMO-4", proj, model.PROpen)

	got, err := store.WithOpenPRs(alice, proj)
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []string{"DEMO-1", "DEMO-4"}, []string{got[0].TaskKey, got[1].TaskKey})
	assert.Equal(t, proj, got[0].ProjectID)
	assert.False(t, got[0].TaskID.IsZero())
	require.Len(t, got[0].PRs, 2)
	assert.Equal(t, "hero/DEMO-1", got[0].PRs[1].Branch)
	of, err := store.OpenPRsOf(alice, []bson.ObjectID{got[1].TaskID, bson.NewObjectID()})
	require.NoError(t, err)
	require.Len(t, of, 1)
	assert.Equal(t, "DEMO-4", of[0].TaskKey)
	_, err = store.WithOpenPRs(context.Background(), proj)
	require.Error(t, err, "no tenant, no records")
}

// Two attempts of one millisecond are told apart also after they were stored.
func TestMergingAttempts(t *testing.T) {
	store, ctx := openStore(t), tenant.Set(context.Background(), "u1")
	d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "A-1", ProjectID: bson.NewObjectID()}
	attempt := func(checks int) *model.AutoMerge {
		return &model.AutoMerge{Repo: "acme/app", Number: 1, SHA: "x", Outcome: model.AutoMergeMerging, Checks: checks, At: utc.Now(), Attempt: bson.NewObjectID()}
	}
	first, second := attempt(1), attempt(2)
	second.At = first.At
	require.NoError(t, d.StartMerging(first))
	require.NoError(t, d.StartMerging(second))
	require.NoError(t, store.Save(ctx, d))

	got, err := store.Find(ctx, d.TaskID)
	require.NoError(t, err)
	require.NoError(t, got.StopMerging(first))
	require.NoError(t, store.Save(ctx, got))
	got, err = store.Find(ctx, d.TaskID)
	require.NoError(t, err)
	require.Len(t, got.AutoMerges, 1)
	assert.Equal(t, second.Attempt, got.AutoMerges[0].Attempt)
	assert.Equal(t, 2, got.AutoMerges[0].Checks)
	assert.Empty(t, got.AutoMerges[0].Under)
}
