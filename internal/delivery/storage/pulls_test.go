//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

func TestMongo_WithPRAndWithHold(t *testing.T) {
	store := openStore(t)
	proj, hold := bson.NewObjectID(), bson.NewObjectID()
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	save := func(ctx context.Context, key string, project bson.ObjectID, number int) {
		t.Helper()
		pr := model.PR{Repo: "acme/app", Number: number, State: model.PROpen, Branch: "hero/" + key}
		pr.AddHold(&model.PRHold{ID: hold, Reason: "why"})
		require.NoError(t, store.Save(ctx, &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, ProjectID: project, PRs: []model.PR{pr}}))
	}
	save(alice, "DEMO-1", proj, 7)
	save(alice, "OTHER-1", bson.NewObjectID(), 7)
	save(bob, "DEMO-1", proj, 7)

	got, err := store.WithPR(alice, proj, 7)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "why", got[0].PRs[0].Hold().Reason)
	got, err = store.WithPR(alice, proj, 8)
	require.NoError(t, err)
	assert.Empty(t, got)
	got, err = store.WithPRBranch(alice, proj, "hero/DEMO-1")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "DEMO-1", got[0].TaskKey)
	got, err = store.WithPRBranch(alice, proj, "hero/DEMO-12")
	require.NoError(t, err)
	assert.Empty(t, got)
	got, err = store.WithHold(alice, proj, hold)
	require.NoError(t, err)
	assert.Len(t, got, 1)
	got, err = store.WithHold(alice, proj, bson.NewObjectID())
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestMongo_WithMerge(t *testing.T) {
	store := openStore(t)
	alice, bob := tenant.Set(context.Background(), "alice"), tenant.Set(context.Background(), "bob")
	for key, merge := range map[string]string{"DEMO-1": "a", "DEMO-2": "b", "DEMO-3": ""} {
		require.NoError(t, store.Save(alice, &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: key, PRs: []model.PR{
			{Repo: "acme/app", Number: 1, State: model.PROpen, HeadSHA: "a"}, {Repo: "acme/app", Number: 2, MergeSHA: merge},
		}}))
	}
	got, err := store.WithMerge(alice, "a")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "DEMO-1", got[0].TaskKey)
	for sha, ctx := range map[string]context.Context{"c": alice, "a": bob} {
		got, err = store.WithMerge(ctx, sha)
		require.NoError(t, err)
		assert.Empty(t, got)
	}
}
