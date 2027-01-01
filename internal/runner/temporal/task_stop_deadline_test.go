package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// stopStore is a run whose task cannot be looked up while broken says so. It keeps the
// failure counter like Mongo, so that the next check reads it.
type stopStore struct {
	broken   func() bool
	attempts int
	expired  bool
}

func (s *stopStore) of(t *testing.T, r *model.Run) *mocks.RunStorage {
	t.Helper()
	m := servingRun(t, r)
	m.EXPECT().ReconcileHostedStop(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, *model.Run) (*model.Run, error) {
		if s.broken != nil && !s.broken() {
			return nil, nil
		}
		s.attempts++
		return nil, errors.New("task lookup unavailable")
	}).Maybe()
	m.EXPECT().ExpireKeeper(mock.Anything, mock.Anything, mock.Anything).
		Run(func(context.Context, *model.Run, time.Time) { s.expired = true }).Return(true, nil).Maybe()
	m.EXPECT().Set(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, _ bson.ObjectID, set bson.D) error {
			for _, f := range set {
				if n, ok := f.Value.(int); ok && f.Key == model.StopFailuresField {
					r.StopFailures = n
				}
			}
			return nil
		}).Maybe()
	return m
}

func TestKeeperExpiryDuringPersistentStopFailure(t *testing.T) {
	beat := utc.Now()
	now := beat
	r := &model.Run{ID: bson.NewObjectID(), TenantID: "demo", KeeperSession: true, State: model.RunRunning, LastBeatAt: &beat}
	store := &stopStore{}
	a := NewActivities(store.of(t, r), nil)
	a.timeFn = func() time.Time { return now }
	check := func() {
		result := runCheck(t, a, r, nil)
		require.False(t, result.Over)
	}
	check()
	check()
	require.Equal(t, 2, store.attempts)
	require.False(t, store.expired)
	now = beat.Add(model.ReadoptionTimeout)
	check()
	require.True(t, store.expired)
	require.Equal(t, 2, store.attempts)
}
