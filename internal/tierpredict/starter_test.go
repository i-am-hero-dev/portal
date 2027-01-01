package tierpredict_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"

	. "iamhero.dev/internal/tierpredict" //nolint:revive // outside the package only to use its mocks
)

// fakeTemporal only records which workflows were started.
type fakeTemporal struct {
	client.Client
	err     error
	started []any
	delays  []time.Duration
}

//nolint:gocritic // the client.Client interface fixes this signature
func (f *fakeTemporal) ExecuteWorkflow(_ context.Context, o client.StartWorkflowOptions, wf any, args ...any) (client.WorkflowRun, error) {
	f.delays = append(f.delays, o.StartDelay)
	f.started = append(f.started, wf, args[0])
	return nil, f.err
}

func TestStarter_OnCreateStartsOnePredictionAtOnce(t *testing.T) {
	r := newRig(t, longText)
	tc := &fakeTemporal{}
	s := NewStarter(tc, "q", r.p.Tiers, r.store, zap.NewNop())
	require.NoError(t, s.OnCreate(r.ctx, r.task))
	require.Len(t, tc.started, 2)
	assert.Equal(t, PredictWorkflow, tc.started[0])
	assert.Zero(t, tc.delays[0], "no hold at creation")
	assert.Equal(t, TriggerCreate, tc.started[1].(Input).Trigger)

	require.NoError(t, s.Predict(r.ctx, r.task))
	assert.Equal(t, TriggerPredictAgain, tc.started[3].(Input).Trigger)
}

// An edit of the description or scenarios in the first minutes predicts
// again; a later one never does.
func TestStarter_EarlyEditPredictsAgainLateEditDoesNot(t *testing.T) {
	r := newRig(t, longText)
	tc := &fakeTemporal{}
	s := NewStarter(tc, "q", r.p.Tiers, r.store, zap.NewNop())

	r.task.CreatedAt = utc.Now().Add(-30 * time.Second)
	require.NoError(t, s.OnContentChanged(r.ctx, r.task))
	require.Len(t, tc.started, 2)
	assert.Equal(t, TriggerEdit, tc.started[1].(Input).Trigger)

	r.task.CreatedAt = utc.Now().Add(-EditWindow - time.Second)
	require.NoError(t, s.OnContentChanged(r.ctx, r.task))
	assert.Len(t, tc.started, 2, "an edit after the window starts nothing")

	r.task.CreatedAt = time.Time{}
	require.NoError(t, s.OnContentChanged(r.ctx, r.task))
	assert.Len(t, tc.started, 2, "a task with no creation time starts nothing")
}

func TestStarter_StartFailureDropsTheRun(t *testing.T) {
	r := newRig(t, longText)
	s := NewStarter(&fakeTemporal{err: errors.New("down")}, "q", r.p.Tiers, r.store, zap.NewNop())
	require.Error(t, s.Predict(r.ctx, r.task))
	run, err := r.store.Latest(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	assert.Equal(t, StateDropped, run.State)
}

// Status says where the latest prediction stands, and is busy only while it runs.
func TestStarter_Status(t *testing.T) {
	r := newRig(t, longText)
	store, _ := newRunStore(t)
	s := NewStarter(&fakeTemporal{}, "q", r.p.Tiers, store, zap.NewNop())
	text, busy, err := s.Status(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	assert.Empty(t, text, "never predicted")
	assert.False(t, busy)

	require.NoError(t, s.Predict(r.ctx, r.task))
	text, busy, err = s.Status(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	assert.Equal(t, "the model is reading the task", text)
	assert.True(t, busy)

	run, err := store.Latest(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	_, err = store.Move(r.ctx, run.TaskID, run.Gen, []string{StateRunning}, StateApplied, nil)
	require.NoError(t, err)
	text, busy, err = s.Status(r.ctx, r.in.TaskID)
	require.NoError(t, err)
	assert.Equal(t, "predicted by the model", text)
	assert.False(t, busy)
}
