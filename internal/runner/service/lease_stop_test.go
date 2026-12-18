package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// emptyQueue is a run store with nothing queued; it counts how often the
// queue was looked at.
type emptyQueue struct {
	createOnlyStore
	looked int
}

func (q *emptyQueue) OldestQueued(context.Context, string, bson.ObjectID, []string, []string) (*model.Run, error) {
	q.looked++
	return nil, runner.ErrRunNotFound
}

// A lease that is waiting for a run answers "nothing" as soon as the hub
// starts to stop, not after its whole wait: the shutdown drain would
// otherwise wait for every connected runner's long poll.
func TestRuns_Lease_EndsWhenTheHubStops(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	s, err := NewRuns(RunConfig{Runs: &emptyQueue{}, Tasks: oneTask{task}, Available: availableYes{}, Workflows: noopWorkflows{}, Log: zap.NewNop()})
	require.NoError(t, err)
	stop := make(chan struct{})
	s.SetStopping(stop)

	done := make(chan error, 1)
	go func() {
		_, lerr := s.Lease(context.Background(), &model.Runner{TenantID: "alice"}, time.Minute)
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
	case <-time.After(3 * time.Second):
		t.Fatal("the lease kept waiting after the hub stopped")
	}
}

// Once the hub is stopping, a lease takes no run from the queue at all: the
// run stays queued for a runner that asks the next hub copy.
func TestRuns_Lease_TakesNoRunAfterShutdownStarted(t *testing.T) {
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	q := &emptyQueue{}
	s, err := NewRuns(RunConfig{Runs: q, Tasks: oneTask{task}, Available: availableYes{}, Workflows: noopWorkflows{}, Log: zap.NewNop()})
	require.NoError(t, err)
	stop := make(chan struct{})
	s.SetStopping(stop)
	close(stop)

	r, err := s.Lease(context.Background(), &model.Runner{TenantID: "alice"}, time.Minute)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	require.Nil(t, r)
	require.Zero(t, q.looked, "the queue was not even looked at, so no run can have been claimed")
}
