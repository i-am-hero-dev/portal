package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/delivery/service"
)

// A commit on the default branch is live once production has it; one that no
// deploy has is known and not live. This is what a hold for a deploy asks.
func TestCommits_CommitsLive(t *testing.T) {
	const sha = "a1b2c3d400000000000000000000000000000000"
	shipped, waits := bson.NewObjectID(), bson.NewObjectID()
	record := func(id bson.ObjectID) model.Delivery {
		return model.Delivery{TaskID: id, Commits: []model.Commit{{SHA: sha, OnDefault: true}}}
	}
	live := record(shipped)
	live.Deploys = []model.Deploy{{Env: model.EnvProduction, SHA: sha}}
	store := mocks.NewStorage(t)
	store.EXPECT().ByTasks(t.Context(), []bson.ObjectID{shipped}).Return([]model.Delivery{live}, nil)
	store.EXPECT().ByTasks(t.Context(), []bson.ObjectID{waits}).Return([]model.Delivery{record(waits)}, nil)

	for id, want := range map[bson.ObjectID]bool{shipped: true, waits: false} {
		got, err := service.Commits{Storage: store}.CommitsLive(t.Context(), map[bson.ObjectID][]string{id: {sha}})
		require.NoError(t, err)
		assert.Equal(t, map[bson.ObjectID]map[string]bool{id: {sha: want}}, got)
	}
}
