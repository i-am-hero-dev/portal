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
	"iamhero.dev/pkg/tenant"
)

// The services are tested on mocks: that what they write is read back as written is checked here.
func TestMongo_SaveKeepsDeploysAndTheCIResult(t *testing.T) {
	store := openStore(t)
	ctx := tenant.Set(context.Background(), "u1")
	at, marked := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 12, 1, 0, 0, time.UTC)
	ci := model.CIResult{RunID: 1, Check: "build", Passed: true, URL: "https://github.com/acme/app/runs/1", StartedAt: at, EndedAt: marked}
	d := &model.Delivery{
		TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", UpdatedAt: at,
		PRs:     []model.PR{{Repo: "acme/app", Number: 7, State: model.PRMerged, MergeSHA: "m", CI: &ci}},
		Commits: []model.Commit{{Repo: "acme/app", SHA: "m", OnDefault: true, ReleasedAt: at, MarkedAt: marked}},
		Deploys: []model.Deploy{{Env: "production", SHA: "m", At: at, MarkedAt: marked}},
	}
	require.NoError(t, store.Save(ctx, d))

	found, err := store.Find(ctx, d.TaskID)
	require.NoError(t, err)
	listed, err := store.ByTasks(ctx, []bson.ObjectID{d.TaskID})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	for _, got := range []*model.Delivery{found, &listed[0]} {
		assert.EqualValues(t, 1, got.Version)
		assert.Equal(t, at, got.UpdatedAt.UTC())
		require.NotNil(t, got.PRs[0].CI)
		assert.Equal(t, ci, *got.PRs[0].CI)
		assert.Equal(t, d.Commits, got.Commits)
		assert.Equal(t, d.Deploys, got.Deploys)
		assert.True(t, got.LandedIn(map[string]bool{"m": true}))
	}
}
