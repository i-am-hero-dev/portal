package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// A claim is stored and released in the name of the agent's person; without
// one (a personal tenant) that is the tenant itself.
func TestSharedTenant_ClaimIsThePersons(t *testing.T) {
	for person, want := range map[string]string{"bob": "bob", "": "tenant-1"} {
		id := bson.NewObjectID()
		var claimedFor, releasedFor string
		store := &mockStorage{
			findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
				return &taskmodel.Task{ID: id, Key: "DEMO-1"}, nil
			},
			setClaimFn: func(_ context.Context, _ bson.ObjectID, c *taskmodel.Claim, _ time.Time) (bool, error) {
				claimedFor = c.OwnerID
				return true, nil
			},
			clearClaimFn: func(_ context.Context, _ bson.ObjectID, _, ownerID string, force bool) error {
				releasedFor = ownerID
				assert.False(t, force)
				return nil
			},
		}
		svc, _ := newTestService(t, store, &mockProjectStorage{})
		ctx := actor.Set(testCtx(), actor.Actor{ID: "key1", Type: actor.TypeAgent})
		if person != "" {
			ctx = actor.WithOwner(ctx, person)
		}
		_, err := svc.Claim(ctx, id.Hex(), time.Hour)
		require.NoError(t, err)
		_, err = svc.Release(ctx, id.Hex())
		require.NoError(t, err)
		assert.Equal(t, want, claimedFor)
		assert.Equal(t, want, releasedFor)
	}
}

type assignStore struct {
	task.HandoffStorage
	got *taskmodel.Assignment
}

func (s *assignStore) FindByID(_ context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	return &taskmodel.Task{ID: id, Key: "DEMO-1"}, nil
}

func (s *assignStore) SetAssignment(_ context.Context, _ *taskmodel.Task, a *taskmodel.Assignment, _ *task.AssignWhen, _ time.Time) (bool, error) {
	s.got = a
	return true, nil
}

// The name of a session is its person's; the others see the id.
func TestSharedTenant_AssignmentKeepsNoSessionName(t *testing.T) {
	store := &assignStore{}
	svc := NewHandoffService(store, nil, &mockPublisher{}, nil, zap.NewNop())
	in := task.AssignInput{SessionID: "s1", SessionName: "bob's import", TTL: time.Hour}

	_, err := svc.Assign(actor.WithOwner(testCtx(), "bob"), bson.NewObjectID().Hex(), in)
	require.NoError(t, err)
	assert.Empty(t, store.got.SessionName)
	assert.Equal(t, "s1", store.got.Holder())

	_, err = svc.Assign(testCtx(), bson.NewObjectID().Hex(), in)
	require.NoError(t, err)
	assert.Equal(t, "bob's import", store.got.SessionName)
}
