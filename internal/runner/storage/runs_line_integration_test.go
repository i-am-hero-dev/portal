//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// line is a queue of alice with tasks that have a priority.
type line struct {
	t    *testing.T
	ses  *mg.Session
	runs *storage.RunStorage
}

func newLine(t *testing.T) *line {
	t.Helper()
	ses := dockermongo.DatabaseWith(t, func(ses *mg.Session) error {
		return storage.NewRunStorage(ses).EnsureIndexes(context.Background())
	})
	return &line{t: t, ses: ses, runs: storage.NewRunStorage(ses)}
}

// add queues a run, made at, of a task of this priority.
func (l *line) add(priority string, at time.Time, change ...func(*model.Run)) *model.Run {
	l.t.Helper()
	r := queuedRun(at)
	_, err := l.ses.Collection("tasks").InsertOne(context.Background(), bson.M{"_id": r.TaskID, "tenantID": "alice", "priority": priority})
	require.NoError(l.t, err)
	for _, f := range change {
		f(r)
	}
	require.NoError(l.t, l.runs.Create(context.Background(), r))
	return r
}

// take leases the run that is first in line for the runner.
func (l *line) take(me bson.ObjectID) (bson.ObjectID, error) {
	ctx := context.Background()
	q, err := l.runs.OldestQueued(ctx, "alice", "alice", me, nil, []string{model.SessionPipeline}, false, true)
	if err != nil {
		return bson.NilObjectID, err
	}
	_, err = l.runs.Lease(ctx, "alice", q.ID, me, "mac", 1, utc.Now())
	return q.ID, err
}

func (l *line) inOrder(want ...*model.Run) {
	l.t.Helper()
	me := bson.NewObjectID()
	for i, r := range want {
		got, err := l.take(me)
		require.NoError(l.t, err)
		require.Equal(l.t, r.ID, got, "place %d", i)
	}
}

// The priority of the task comes first, the age after it; the orchestrator is before all.
func TestLine_PriorityThenAge(t *testing.T) {
	l, now := newLine(t), utc.Now()
	ago := func(h int) time.Time { return now.Add(-time.Duration(h) * time.Hour) }
	low := l.add("low", ago(9))
	medium := l.add("medium", ago(8))
	unknown := l.add("", ago(7))
	high := l.add("high", ago(6))
	sameTime := l.add("high", ago(6))
	critical := l.add("critical", ago(1))
	boss := l.add("low", ago(0), func(r *model.Run) { r.Orchestrator = &model.OrchestratorJob{} })
	l.inOrder(boss, critical, high, sameTime, medium, unknown, low)
}

// A run that this runner may not take does not hold the line.
func TestLine_ARunOfAnotherMachineIsPassedOver(t *testing.T) {
	l, now, other := newLine(t), utc.Now(), bson.NewObjectID()
	l.add("critical", now, func(r *model.Run) { r.PinnedRunnerID = &other })
	low := l.add("low", now)
	l.inOrder(low)
}

// A run from before the ranks comes after the lowest one, however old it is.
func TestLine_ARunWithoutARankComesLast(t *testing.T) {
	l, now := newLine(t), utc.Now()
	old := queuedRun(now.Add(-time.Hour))
	old.ID = bson.NewObjectID()
	_, err := l.ses.Collection("agent_runs").InsertOne(context.Background(),
		bson.M{"_id": old.ID, "tenantID": "alice", "ownerID": "alice", "state": model.RunQueued, "mode": old.Mode, "pipeline": old.Pipeline, "createdAt": old.CreatedAt, "live": true, "taskID": old.TaskID})
	require.NoError(t, err)
	low := l.add("low", now)
	l.inOrder(low, old)
}

// The place is that of the time the run was made.
func TestLine_ALaterPriorityMovesNoRun(t *testing.T) {
	l, now := newLine(t), utc.Now()
	first := l.add("high", now.Add(-time.Hour))
	second := l.add("medium", now)
	_, err := l.ses.Collection("tasks").UpdateOne(context.Background(), bson.M{"_id": second.TaskID}, bson.M{"$set": bson.M{"priority": "critical"}})
	require.NoError(t, err)
	l.inOrder(first, second)
}

// Two runners that ask at once: one gets the run, the other none.
func TestLine_TwoRunnersAtOnce(t *testing.T) {
	l := newLine(t)
	l.add("high", utc.Now())
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = l.take(bson.NewObjectID()) })
	}
	wg.Wait()
	if errs[0] != nil {
		errs[0], errs[1] = errs[1], errs[0]
	}
	require.NoError(t, errs[0])
	assert.ErrorIs(t, errs[1], runner.ErrRunNotFound)
}
