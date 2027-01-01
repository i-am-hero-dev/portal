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
	"iamhero.dev/pkg/tenant"
)

// What the release reads of the records: only the pull requests of each, and the keys of
// the tasks whose release a commit was.
func TestMongo_PullsAndDeployedAs(t *testing.T) {
	store := storage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	project := bson.NewObjectID()
	save := func(ctx context.Context, key string, of bson.ObjectID, sha string, deploys ...model.Deploy) bson.ObjectID {
		t.Helper()
		d := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: of, Deploys: deploys,
			Commits: []model.Commit{{Repo: "acme/app", SHA: sha}}, PRs: []model.PR{{Repo: "acme/app", Number: 1}}}
		require.NoError(t, store.Save(ctx, d))
		return d.TaskID
	}
	live := func(env, sha string) model.Deploy { return model.Deploy{Env: env, SHA: sha} }
	two := save(alice, "DEMO-2", project, "a", live(model.EnvProduction, "r"))
	one := save(alice, "DEMO-1", project, "b", live("staging", "r"), live(model.EnvProduction, "r"))
	save(alice, "DEMO-3", project, "c", live("staging", "r"), live(model.EnvProduction, "other"))
	save(alice, "DEMO-4", bson.NewObjectID(), "d", live(model.EnvProduction, "r"))
	save(bob, "DEMO-5", project, "a", live(model.EnvProduction, "r"))

	check := func(got []model.Delivery, err error, keys ...string) {
		t.Helper()
		require.NoError(t, err)
		var have []string
		for i := range got {
			have = append(have, got[i].TaskKey)
			assert.Len(t, got[i].PRs, 1)
			assert.Empty(t, got[i].Commits, "the commits are not read")
			assert.Empty(t, got[i].Deploys)
		}
		assert.ElementsMatch(t, keys, have)
	}
	got, err := store.PullsWithCommits(alice, []string{"a", "b"})
	check(got, err, "DEMO-2", "DEMO-1")
	got, err = store.PullsByTasks(alice, []bson.ObjectID{one, two})
	check(got, err, "DEMO-1", "DEMO-2")
	for _, empty := range []func() ([]model.Delivery, error){
		func() ([]model.Delivery, error) { return store.PullsWithCommits(alice, nil) },
		func() ([]model.Delivery, error) { return store.PullsByTasks(alice, nil) },
	} {
		got, err = empty()
		check(got, err)
	}

	got, err = store.WithCommits(alice, []string{"b"})
	require.NoError(t, err)
	require.Len(t, got, 1, "only the records that have the commit")
	assert.Equal(t, "DEMO-1", got[0].TaskKey)

	got, err = store.DeployedAs(alice, project, model.EnvProduction, "r")
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []string{"DEMO-1", "DEMO-2"}, []string{got[0].TaskKey, got[1].TaskKey}, "by key")
}
