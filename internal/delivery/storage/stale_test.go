//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestMongo_SaveRefusesAStaleRecord(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	store := storage.New(ses)
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "u1")
	id := bson.NewObjectID()

	// Two writers that both found no record.
	one, two := &model.Delivery{TaskID: id, TaskKey: "DEMO-1"}, &model.Delivery{TaskID: id, TaskKey: "DEMO-1"}
	require.NoError(t, store.Save(ctx, one))
	require.ErrorIs(t, store.Save(ctx, two), delivery.ErrStale)
	require.NoError(t, store.Save(ctx, one), "the writer goes on with what it saved")

	two, err := store.Find(ctx, id)
	require.NoError(t, err)
	require.NoError(t, store.Save(ctx, one))
	require.ErrorIs(t, store.Save(ctx, two), delivery.ErrStale)

	// A record from before versions were counted.
	old := bson.NewObjectID()
	_, err = ses.Collection("task_deliveries").InsertOne(ctx, bson.D{{Key: "tenantID", Value: "u1"}, {Key: "taskID", Value: old}, {Key: "taskKey", Value: "DEMO-2"}})
	require.NoError(t, err)
	one, err = store.Find(ctx, old)
	require.NoError(t, err)
	two, err = store.Find(ctx, old)
	require.NoError(t, err)
	require.NoError(t, store.Save(ctx, one))
	require.ErrorIs(t, store.Save(ctx, two), delivery.ErrStale)
}

func TestChange_WritersAtOnceLoseNothing(t *testing.T) {
	store := storage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "u1")
	of := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", ProjectID: bson.NewObjectID()}
	const writers = 10
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			_, _, err := delivery.Change(ctx, store, of, func(d *model.Delivery) bool {
				d.AddCommit(&model.Commit{Repo: "acme/app", SHA: fmt.Sprintf("%040d", i)})
				return true
			})
			assert.NoError(t, err)
		})
	}
	wg.Wait()
	d, err := store.Find(ctx, of.TaskID)
	require.NoError(t, err)
	assert.Len(t, d.Commits, writers)
	assert.EqualValues(t, writers, d.Version)
}

func TestMongo_Holding(t *testing.T) {
	store := storage.New(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "u1")
	for key, d := range map[string]*model.Delivery{
		"DEMO-1": {Commits: []model.Commit{{SHA: "a"}}},
		"DEMO-2": {PRs: []model.PR{{Number: 1, HeadSHA: "a"}}},
		"DEMO-3": {PRs: []model.PR{{Number: 1, HeadSHA: "b", OldHeads: []string{"a"}}}},
		"DEMO-4": {PRs: []model.PR{{Number: 1, HeadSHA: "b", Commits: []string{"a"}}}},
		"DEMO-5": {Branches: []model.Branch{{LastSHA: "a"}}},
		"DEMO-6": {Branches: []model.Branch{{LastSHA: "b", Old: []string{"a"}}}},
		"DEMO-7": {Branches: []model.Branch{{LastSHA: "b"}}},
	} {
		d.TaskID, d.TaskKey = bson.NewObjectID(), key
		require.NoError(t, store.Save(ctx, d))
	}
	got, err := store.Holding(ctx, "a")
	require.NoError(t, err)
	assert.Len(t, got, 6)
	for i := range got {
		assert.NotEqual(t, "DEMO-7", got[i].TaskKey)
	}
	got, err = store.Holding(tenant.Set(context.Background(), "u2"), "a")
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestMongo_WithHead(t *testing.T) {
	store := storage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "u1")
	byCommit := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1"}
	byCommit.AddCommit(&model.Commit{Repo: "acme/app", SHA: "a"})
	byHead := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-2"}
	byHead.SetPR(&model.PR{Repo: "acme/app", Number: 1, HeadSHA: "a"})
	other := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-3"}
	other.AddCommit(&model.Commit{Repo: "acme/app", SHA: "b"})
	for _, d := range []*model.Delivery{byCommit, byHead, other} {
		require.NoError(t, store.Save(ctx, d))
	}
	got, err := store.WithHead(ctx, "a")
	require.NoError(t, err)
	keys := make([]string, 0, len(got))
	for i := range got {
		keys = append(keys, got[i].TaskKey)
	}
	assert.ElementsMatch(t, []string{"DEMO-1", "DEMO-2"}, keys)
	got, err = store.WithHead(tenant.Set(context.Background(), "u2"), "a")
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestMongo_HoldingAny(t *testing.T) {
	store := storage.New(dockermongo.OwnDatabase(t))
	require.NoError(t, store.EnsureIndexes(context.Background()))
	ctx := tenant.Set(context.Background(), "u1")
	under := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1"}
	under.SetPR(&model.PR{Repo: "acme/app", Number: 1, HeadSHA: "h", Commits: []string{"m", "h"}})
	byCommit := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-2"}
	byCommit.AddCommit(&model.Commit{Repo: "acme/app", SHA: "c"})
	for _, d := range []*model.Delivery{under, byCommit} {
		require.NoError(t, store.Save(ctx, d))
	}
	got, err := store.HoldingAny(ctx, []string{"m", "c", "x"})
	require.NoError(t, err)
	require.Len(t, got, 2)
	long := &model.Delivery{TaskID: bson.NewObjectID(), TaskKey: "DEMO-3"}
	long.AddCommit(&model.Commit{Repo: "acme/app", SHA: strings.Repeat("ab", 20)})
	require.NoError(t, store.Save(ctx, long))
	for asked, found := range map[string]int{"abababa": 1, "ababab": 0, "bababab": 0} { // 7 digits begin a hash
		got, err = store.HoldingAny(ctx, []string{asked})
		require.NoError(t, err)
		assert.Len(t, got, found, asked)
	}
	got, err = store.HoldingAny(tenant.Set(context.Background(), "u2"), []string{"m", "c"})
	require.NoError(t, err)
	assert.Empty(t, got)
}
