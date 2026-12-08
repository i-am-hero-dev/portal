package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// renewFixture is a task with a claim and a recorder of RenewClaim calls.
type renewFixture struct {
	svc    *TaskService
	id     bson.ObjectID
	claim  *taskmodel.Claim
	writes []time.Time // "until" of every storage write
}

func newRenewFixture(t *testing.T, claim *taskmodel.Claim) *renewFixture {
	t.Helper()
	f := &renewFixture{id: bson.NewObjectID(), claim: claim}
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: f.id, Key: "HERO-1", Claim: f.claim}, nil
		},
		renewClaimFn: func(_ context.Context, _ bson.ObjectID, _, until time.Time) (bool, error) {
			f.writes = append(f.writes, until)
			f.claim.ExpiresAt = until
			return true, nil
		},
	}
	f.svc, _ = newTestService(t, store, &mockProjectStorage{})
	return f
}

func TestTaskService_RenewClaimFromSession_ExtendsByStoredTTL(t *testing.T) {
	now := utc.Now()
	f := newRenewFixture(t, &taskmodel.Claim{ActorID: "tok", TTLSeconds: 3600, ExpiresAt: now.Add(10 * time.Minute)})

	ok, err := f.svc.RenewClaimFromSession(testCtx(), f.id.Hex())
	require.NoError(t, err)
	require.True(t, ok)
	require.Len(t, f.writes, 1)
	assert.WithinDuration(t, now.Add(time.Hour), f.writes[0], 5*time.Second, "stored 60 min TTL, not the 30 min default")
}

func TestTaskService_RenewClaimFromSession_DefaultsTo30MinWithoutTTL(t *testing.T) {
	now := utc.Now()
	f := newRenewFixture(t, &taskmodel.Claim{ActorID: "tok", ExpiresAt: now.Add(time.Minute)})

	ok, err := f.svc.RenewClaimFromSession(testCtx(), f.id.Hex())
	require.NoError(t, err)
	require.True(t, ok)
	assert.WithinDuration(t, now.Add(DefaultClaimTTL), f.writes[0], 5*time.Second)
}

func TestTaskService_RenewClaimFromSession_CapsLeaseAt24h(t *testing.T) {
	now := utc.Now()
	f := newRenewFixture(t, &taskmodel.Claim{ActorID: "tok", TTLSeconds: 100 * 3600, ExpiresAt: now.Add(time.Minute)})

	_, err := f.svc.RenewClaimFromSession(testCtx(), f.id.Hex())
	require.NoError(t, err)
	assert.WithinDuration(t, now.Add(24*time.Hour), f.writes[0], 5*time.Second)
}

func TestTaskService_RenewClaimFromSession_ThrottlesWhileLeaseIsFresh(t *testing.T) {
	now := utc.Now()
	// 20 of 30 minutes left: at least lease/2, so no write.
	f := newRenewFixture(t, &taskmodel.Claim{ActorID: "tok", ExpiresAt: now.Add(20 * time.Minute)})

	ok, err := f.svc.RenewClaimFromSession(testCtx(), f.id.Hex())
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, f.writes)
}

func TestTaskService_RenewClaimFromSession_NeverCreatesOrRevivesAClaim(t *testing.T) {
	now := utc.Now()
	for name, claim := range map[string]*taskmodel.Claim{
		"unclaimed": nil,
		"expired":   {ActorID: "tok", ExpiresAt: now.Add(-time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRenewFixture(t, claim)
			ok, err := f.svc.RenewClaimFromSession(testCtx(), f.id.Hex())
			require.NoError(t, err)
			assert.False(t, ok)
			assert.Empty(t, f.writes)
		})
	}
}

func TestTaskService_RenewClaimFromSession_InvalidID(t *testing.T) {
	f := newRenewFixture(t, nil)
	_, err := f.svc.RenewClaimFromSession(testCtx(), "nope")
	require.Error(t, err)
}

// The claim stores the person next to the token, and release passes both to
// storage, which matches either (see the dockertest in claim_storage_test.go).
func TestTaskService_Claim_StoresOwnerAndTTL_ReleasePassesOwner(t *testing.T) {
	var saved *taskmodel.Claim
	var gotActor, gotOwner string
	var gotForce bool
	id := bson.NewObjectID()
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Key: "HERO-1"}, nil
		},
		setClaimFn: func(_ context.Context, _ bson.ObjectID, c *taskmodel.Claim, _ time.Time) (bool, error) {
			saved = c
			return true, nil
		},
		clearClaimFn: func(_ context.Context, _ bson.ObjectID, actorID, ownerID string, force bool) error {
			gotActor, gotOwner, gotForce = actorID, ownerID, force
			return nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	ctx := actor.Set(testCtx(), actor.Actor{ID: "token-2", Type: actor.TypeAgent, Name: "MCP"})

	_, err := svc.Claim(ctx, id.Hex(), time.Hour)
	require.NoError(t, err)
	assert.Equal(t, "tenant-1", saved.OwnerID)
	assert.Equal(t, "token-2", saved.ActorID, "the token stays for display")
	assert.Equal(t, int64(3600), saved.TTLSeconds)

	_, err = svc.Release(ctx, id.Hex())
	require.NoError(t, err)
	assert.Equal(t, "token-2", gotActor)
	assert.Equal(t, "tenant-1", gotOwner)
	assert.False(t, gotForce, "an agent token is not forced")
}
