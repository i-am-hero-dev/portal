package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// A signed-in person ends any claim on a task, also one of another member's agent.
func TestRelease_ByAPersonIsForced(t *testing.T) {
	id, forced := bson.NewObjectID(), false
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Key: "DEMO-1"}, nil
		},
		clearClaimFn: func(_ context.Context, _ bson.ObjectID, _, _ string, force bool) error {
			forced = force
			return nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	_, err := svc.Release(actor.Set(testCtx(), actor.Actor{ID: "alice", Type: actor.TypeUser}), id.Hex())
	require.NoError(t, err)
	assert.True(t, forced)
}
