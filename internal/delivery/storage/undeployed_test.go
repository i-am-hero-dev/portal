//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestMongo_Undeployed(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_undeployed")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "u1")
	proj := bson.NewObjectID()

	save := func(key string, fn func(d *model.Delivery)) {
		t.Helper()
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: proj}
		fn(d)
		require.NoError(t, store.Save(ctx, d))
	}
	save("A-1", func(d *model.Delivery) { d.AddCommit(&model.Commit{SHA: "1", OnDefault: true}) }) // merged, not live
	save("A-2", func(d *model.Delivery) { d.SetPR(&model.PR{Number: 1, State: model.PRMerged}) })  // merged PR
	save("A-3", func(d *model.Delivery) { d.SetBranch(model.Branch{Name: "f/A-3"}) })              // only a branch
	save("A-4", func(d *model.Delivery) {                                                          // live
		d.AddCommit(&model.Commit{SHA: "4", OnDefault: true})
		d.SetDeploy(model.Deploy{Env: "production", SHA: "4"}, nil)
	})
	save("A-5", func(d *model.Delivery) { // live on staging only
		d.AddCommit(&model.Commit{SHA: "5", OnDefault: true})
		d.SetDeploy(model.Deploy{Env: "staging", SHA: "5"}, nil)
	})
	t0 := time.Date(2026, 12, 3, 23, 34, 0, 0, time.UTC)
	save("A-6", func(d *model.Delivery) { // deployed, then merged again (HERO-293)
		d.AddCommit(&model.Commit{SHA: "6a", OnDefault: true, At: t0.Add(-time.Hour)})
		d.SetDeploy(model.Deploy{Env: "production", SHA: "6a", At: t0}, nil)
		d.AddCommit(&model.Commit{SHA: "6b", OnDefault: true, At: t0.Add(9 * time.Hour)})
	})

	save("A-7", func(d *model.Delivery) { // merged into another branch than the default one
		d.SetPR(&model.PR{Number: 7, State: model.PRMerged, Base: "next"})
	})

	got, err := store.Undeployed(ctx, proj, "production")
	require.NoError(t, err)
	keys := make([]string, 0, len(got))
	for i := range got {
		keys = append(keys, got[i].TaskKey)
	}
	assert.ElementsMatch(t, []string{"A-1", "A-2", "A-5", "A-6"}, keys)

	other, err := store.Undeployed(tenant.Set(context.Background(), "u2"), proj, "production")
	require.NoError(t, err)
	assert.Empty(t, other)
}
