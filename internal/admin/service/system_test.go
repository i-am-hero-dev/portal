package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/admin/model"
	"iamhero.dev/internal/admin/service"
)

// sysStore answers the two Mongo reads of the System panel.
type sysStore struct {
	store
	err error
}

func (s sysStore) RunnerCounts(context.Context, time.Time) (model.RunnerCounts, error) {
	return model.RunnerCounts{Paired: 4, Online: 2}, s.err
}
func (s sysStore) FailedRuns(context.Context, time.Time) (int64, error) { return 3, nil }

// sysProbe is a Temporal probe with set answers; asked records the window of
// the workflow count.
type sysProbe struct {
	waiter model.Waiter
	count  int64
	err    error
	from   time.Time
}

func (p *sysProbe) Waiter(context.Context) (model.Waiter, error) { return p.waiter, p.err }
func (p *sysProbe) FailedWorkflows(_ context.Context, from time.Time) (int64, error) {
	p.from = from
	return p.count, p.err
}

// With a probe that answers, the panel has the waiter and the workflow count
// for the last 24 hours.
func TestSystem_WithProbe(t *testing.T) {
	p := &sysProbe{waiter: model.Waiter{Known: true, Pollers: 2}, count: 5}
	svc, err := service.New(sysStore{})
	require.NoError(t, err)
	got, err := svc.WithProbe(p).System(context.Background())
	require.NoError(t, err)
	assert.Equal(t, model.RunnerCounts{Paired: 4, Online: 2}, got.Runners)
	assert.EqualValues(t, 3, got.Errors.FailedRuns)
	assert.True(t, got.Waiter.Known)
	assert.True(t, got.Errors.WorkflowsKnown)
	assert.EqualValues(t, 5, got.Errors.FailedWorkflows)
	assert.WithinDuration(t, got.Now.Add(-24*time.Hour), p.from, time.Second)
}

// A probe that fails, or no probe at all, leaves the waiter and the workflow
// count unknown; the page still gets the Mongo numbers.
func TestSystem_TemporalDown_LeavesUnknown(t *testing.T) {
	for name, probe := range map[string]*sysProbe{"probe fails": {err: errors.New("no route")}, "no probe": nil} {
		svc, err := service.New(sysStore{})
		require.NoError(t, err)
		svc.WithUsage(nil, zap.NewNop())
		if probe != nil {
			svc.WithProbe(probe)
		}
		got, err := svc.System(context.Background())
		require.NoError(t, err, name)
		assert.False(t, got.Waiter.Known, name)
		assert.False(t, got.Errors.WorkflowsKnown, name)
		assert.EqualValues(t, 4, got.Runners.Paired, name)
	}
}

// A Mongo failure fails the call: there is nothing honest to show.
func TestSystem_MongoFails(t *testing.T) {
	svc, err := service.New(sysStore{err: errors.New("mongo down")})
	require.NoError(t, err)
	_, err = svc.System(context.Background())
	require.Error(t, err)
}
