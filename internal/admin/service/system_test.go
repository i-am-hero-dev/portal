package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

type sampleReader struct {
	sample model.TemporalSample
	err    error
}

func (r sampleReader) TemporalSample(context.Context) (model.TemporalSample, error) {
	return r.sample, r.err
}

func TestSystem_ReadsFreshSample(t *testing.T) {
	at := time.Now().UTC().Add(-10 * time.Second)
	count := int64(5)
	svc, err := service.New(sysStore{})
	require.NoError(t, err)
	got, err := svc.WithTemporalSamples(sampleReader{sample: model.TemporalSample{
		At: at, Waiter: model.Waiter{Known: true, Pollers: 2}, FailedWorkflows: &count,
	}}).System(context.Background())
	require.NoError(t, err)
	assert.Equal(t, model.RunnerCounts{Paired: 4, Online: 2}, got.Runners)
	assert.EqualValues(t, 3, got.Errors.FailedRuns)
	assert.True(t, got.Waiter.Known)
	assert.True(t, got.Errors.WorkflowsKnown)
	assert.EqualValues(t, 5, got.Errors.FailedWorkflows)
	assert.Equal(t, at, got.TemporalSampleAt)
	assert.False(t, got.TemporalStale)
}

func TestSystem_MissingOrOldSampleDoesNotClaimHealthyTemporal(t *testing.T) {
	count := int64(5)
	cases := map[string]sampleReader{
		"missing":       {},
		"storage fails": {err: errors.New("no route")},
		"stale": {sample: model.TemporalSample{
			At: time.Now().UTC().Add(-3 * time.Minute), Waiter: model.Waiter{Known: true, Pollers: 2}, FailedWorkflows: &count,
		}},
	}
	for name, reader := range cases {
		t.Run(name, func(t *testing.T) {
			svc, err := service.New(sysStore{})
			require.NoError(t, err)
			got, err := svc.WithTemporalSamples(reader).System(context.Background())
			require.NoError(t, err)
			assert.False(t, got.Waiter.Known)
			assert.False(t, got.Errors.WorkflowsKnown)
			assert.Equal(t, name == "stale", got.TemporalStale)
			assert.EqualValues(t, 4, got.Runners.Paired)
		})
	}
}

// A Mongo failure fails the call: there is nothing honest to show.
func TestSystem_MongoFails(t *testing.T) {
	svc, err := service.New(sysStore{err: errors.New("mongo down")})
	require.NoError(t, err)
	_, err = svc.System(context.Background())
	require.Error(t, err)
}
