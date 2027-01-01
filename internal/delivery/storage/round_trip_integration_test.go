//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/filltest"
	"iamhero.dev/pkg/tenant"
)

// A record is stored whole, and each read of a part of it gives that part whole.
func TestMongo_EveryFieldOfTheReads(t *testing.T) {
	store := storage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "alice")
	full := &model.Delivery{}
	filltest.Fill(full)
	full.Version, full.PRs[0].State = 0, model.PROpen
	require.NoError(t, store.Save(ctx, full))

	got, err := store.Find(ctx, full.TaskID)
	require.NoError(t, err)
	want := *full
	want.ID = got.ID
	require.Equal(t, &want, got)

	part := func(keep func(*model.Delivery)) []model.Delivery {
		d := model.Delivery{ID: want.ID, TaskID: want.TaskID, TaskKey: want.TaskKey, ProjectID: want.ProjectID}
		keep(&d)
		return []model.Delivery{d}
	}
	pulls := part(func(d *model.Delivery) { d.PRs = want.PRs })
	open := part(func(d *model.Delivery) { d.Branches, d.PRs, d.AutoMerges = want.Branches, want.PRs, want.AutoMerges })
	for name, c := range map[string]struct {
		read func() ([]model.Delivery, error)
		want []model.Delivery
	}{
		"pulls with commits": {func() ([]model.Delivery, error) { return store.PullsWithCommits(ctx, []string{want.Commits[0].SHA}) }, pulls},
		"pulls by tasks":     {func() ([]model.Delivery, error) { return store.PullsByTasks(ctx, []bson.ObjectID{want.TaskID}) }, pulls},
		"with open pulls":    {func() ([]model.Delivery, error) { return store.WithOpenPRs(ctx, want.ProjectID) }, open},
		"open pulls of":      {func() ([]model.Delivery, error) { return store.OpenPRsOf(ctx, []bson.ObjectID{want.TaskID}) }, open},
		"deployed as": {func() ([]model.Delivery, error) {
			return store.DeployedAs(ctx, want.ProjectID, want.Deploys[0].Env, want.Deploys[0].SHA)
		}, []model.Delivery{{ID: want.ID, TaskKey: want.TaskKey}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := c.read()
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
}
