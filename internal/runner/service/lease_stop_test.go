package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// emptyQueue is a run store with nothing queued; it counts how often the
// queue was looked at.
type emptyQueue struct {
	store  *mocks.RunStorage
	looked int
}

func newEmptyQueue(t *testing.T) *emptyQueue {
	t.Helper()
	q := &emptyQueue{store: mocks.NewRunStorage(t)}
	q.store.EXPECT().OldestQueued(mock.Anything, "alice", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string, string, bson.ObjectID, []string, []string, bool, bool, ...bson.ObjectID) (*model.Run, error) {
			q.looked++
			return nil, runner.ErrRunNotFound
		}).Maybe()
	return q
}

// A lease that is waiting for a run answers "nothing" as soon as the hub
// starts to stop, not after its whole wait: the shutdown drain would
// otherwise wait for every connected runner's long poll.
func TestRuns_Lease_EndsWhenTheHubStops(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	s, err := NewRuns(RunConfig{Runs: newEmptyQueue(t).store, Tasks: givenTasks(t, task), Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	stop := make(chan struct{})
	s.SetStopping(stop)

	done := make(chan error, 1)
	go func() {
		_, lerr := s.Lease(context.Background(), &model.Runner{TenantID: "alice"}, time.Minute, false)
		done <- lerr
	}()
	select {
	case <-done:
		t.Fatal("the lease returned before the hub stopped")
	case <-time.After(100 * time.Millisecond):
	}
	close(stop)
	select {
	case lerr := <-done:
		require.ErrorIs(t, lerr, runner.ErrRunNotFound)
	case <-time.After(15 * time.Second):
		t.Fatal("the lease kept waiting after the hub stopped")
	}
}

// Once the hub is stopping, a lease takes no run from the queue at all: the
// run stays queued for a runner that asks the next hub copy.
func TestRuns_Lease_TakesNoRunAfterShutdownStarted(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	q := newEmptyQueue(t)
	s, err := NewRuns(RunConfig{Runs: q.store, Tasks: givenTasks(t, task), Available: availableTasks(t), Workflows: quietWorkflows(t), Log: zap.NewNop()})
	require.NoError(t, err)
	stop := make(chan struct{})
	s.SetStopping(stop)
	close(stop)

	r, err := s.Lease(context.Background(), &model.Runner{TenantID: "alice"}, time.Minute, false)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	require.Nil(t, r)
	require.Zero(t, q.looked, "the queue was not even looked at, so no run can have been claimed")
}
