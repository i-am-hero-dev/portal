package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// A holder says that it only waits, says so again, and goes on: claiming without the
// reason ends the wait, whoever forgets it is taken as working.
func TestTaskService_ClaimWaiting(t *testing.T) {
	id := bson.NewObjectID()
	var claim *taskmodel.Claim
	store := &mockStorage{
		findByIDFn: func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
			return &taskmodel.Task{ID: id, Key: "DEMO-1", Claim: claim}, nil
		},
		setClaimFn: func(_ context.Context, _ bson.ObjectID, c *taskmodel.Claim, _ time.Time) (bool, error) {
			claim = c
			return true, nil
		},
	}
	svc, _ := newTestService(t, store, &mockProjectStorage{})
	take := func(waitsFor string) {
		_, err := svc.ClaimWaiting(testCtx(), id.Hex(), time.Hour, waitsFor)
		require.NoError(t, err)
	}
	take("  CI \n run 12 ")
	require.NotNil(t, claim.Waits)
	assert.Equal(t, "CI run 12", claim.Waits.For)
	since := claim.Waits.At.Add(-time.Hour)
	claim.Waits.At = since

	take("CI run 13")
	require.NotNil(t, claim.Waits)
	assert.Equal(t, taskmodel.ClaimWait{For: "CI run 13", At: since}, *claim.Waits, "it waits since the first one")

	_, err := svc.ClaimWaiting(testCtx(), id.Hex(), 0, "a day of logs")
	require.NoError(t, err)
	assert.Equal(t, int64(24*3600), claim.TTLSeconds, "nothing renews it meanwhile")

	_, err = svc.Claim(testCtx(), id.Hex(), 0)
	require.NoError(t, err)
	assert.Nil(t, claim.Waits)
	assert.Equal(t, int64(30*60), claim.TTLSeconds)

	take(strings.Repeat("щ", taskmodel.MaxClaimWait))
	require.NotNil(t, claim.Waits)
	_, err = svc.ClaimWaiting(testCtx(), id.Hex(), time.Hour, strings.Repeat("щ", taskmodel.MaxClaimWait+1))
	require.ErrorContains(t, err, "200 characters")
}
