package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// stores has Create keep the run it got and answer err.
func (o *orch) stores(err error, then func()) *[]*model.Run {
	var out []*model.Run
	o.store.EXPECT().Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, r *model.Run) error {
		out = append(out, r)
		if then != nil {
			then()
		}
		return err
	}).Once()
	return &out
}

func TestStartOrchestrator_QueuesAHostedSessionWithoutARepo(t *testing.T) {
	o := newOrch(t)
	made := o.stores(nil, nil)
	o.flows.EXPECT().StartRun(mock.Anything, mock.Anything).Return(nil).Once()
	in := o.start()
	require.NoError(t, o.own().StartOrchestrator(o.ctx, in))
	r := (*made)[0]
	assert.Equal(t, in.ID, r.ID)
	assert.Equal(t, "alice", r.OwnerID)
	assert.Equal(t, in.Slot, r.Slot)
	assert.Equal(t, model.SessionPipeline, r.Pipeline)
	assert.Equal(t, model.OrchestratorLane, r.Lane, "not a run of its goal")
	assert.Equal(t, o.machines[0].ID, *r.PinnedRunnerID)
	assert.Empty(t, r.Repos)
	assert.Equal(t, "the rules", r.Orchestrator.Rules)
	assert.Equal(t, "what woke it", r.Orchestrator.Prompt)
	assert.Equal(t, in.ID, r.Orchestrator.Tick.ID)
	assert.Zero(t, o.unspent)
}

func TestStartOrchestrator_ATakenPlaceGivesTheUseBack(t *testing.T) {
	o := newOrch(t)
	o.stores(runner.ErrSlotTaken, nil)
	require.ErrorIs(t, o.own().StartOrchestrator(o.ctx, o.start()), runner.ErrSlotTaken)
	assert.Equal(t, 1, o.unspent, "the use of the day is given back")
}

func TestStart_WithoutAWorkflowNothingStaysLive(t *testing.T) {
	o := newOrch(t)
	made := o.stores(nil, nil)
	o.flows.EXPECT().StartRun(mock.Anything, mock.Anything).Return(errors.New("no temporal")).Once()
	o.store.EXPECT().SetIfQueued(mock.Anything, "alice", mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ string, id bson.ObjectID, set bson.D) (bool, error) {
			assert.Equal(t, (*made)[0].ID, id)
			assert.Contains(t, set, bson.E{Key: "state", Value: model.RunFailed})
			return true, nil
		}).Once()
	require.ErrorContains(t, o.own().StartOrchestrator(o.ctx, o.start()), "no temporal")
	assert.Equal(t, 1, o.unspent)
}

// The run is stored and the answer says it is not, maybe with the caller's context gone.
func TestStartOrchestrator_LostAnswerStillGetsAWorkflow(t *testing.T) {
	o := newOrch(t)
	ctx, cancel := context.WithCancel(o.ctx)
	made := o.stores(errors.New("connection reset"), cancel)
	o.store.EXPECT().Get(mock.Anything, "alice", mock.Anything).RunAndReturn(func(context.Context, string, bson.ObjectID) (*model.Run, error) { return (*made)[0], nil })
	o.flows.EXPECT().StartRun(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ *model.Run) error { return ctx.Err() }).Once()
	require.NoError(t, o.own().StartOrchestrator(ctx, o.start()))
	assert.Zero(t, o.unspent)
}

func TestStartOrchestrator_Machines(t *testing.T) {
	gone := bson.NewObjectID()
	for want, set := range map[string]func(o *orch){
		"too old":                   func(o *orch) { o.machines[0].Status.Orchestrates = false },
		"does not host sessions":    func(o *orch) { o.machines[0].Status.Pipelines = nil },
		"several machines":          func(o *orch) { o.machines = append(o.machines, hostingMachine("laptop")) },
		"project's default machine": func(o *orch) { o.def = &model.RunDefault{RunnerID: &gone} },
	} {
		t.Run(want, func(t *testing.T) {
			o := newOrch(t)
			set(o)
			err := o.own().StartOrchestrator(o.ctx, o.start())
			require.ErrorContains(t, err, want)
			assert.Equal(t, 409, errx.HTTPStatus(err))
		})
	}
	o := newOrch(t)
	o.machines = append(o.machines, hostingMachine("laptop"))
	o.def = &model.RunDefault{RunnerID: &o.machines[1].ID}
	made := o.stores(nil, nil)
	o.flows.EXPECT().StartRun(mock.Anything, mock.Anything).Return(nil).Once()
	require.NoError(t, o.own().StartOrchestrator(o.ctx, o.start()))
	assert.Equal(t, o.machines[1].ID, *(*made)[0].PinnedRunnerID)
}

// A run that a crash left without its workflow gets one; one that is over does not.
func TestWatch_OnlyALiveRun(t *testing.T) {
	for state, starts := range map[string]int{model.RunQueued: 1, model.RunRunning: 1, model.RunCleaned: 0, model.RunFailed: 0} {
		o := newOrch(t)
		r := o.orchestratorRun()
		r.State = state
		o.store.EXPECT().Get(mock.Anything, "alice", r.ID).Return(r, nil).Once()
		if starts > 0 {
			o.flows.EXPECT().StartRun(mock.Anything, r).Return(nil).Once()
		}
		closed, err := o.own().Watch(o.ctx, r.ID)
		require.NoError(t, err, state)
		assert.False(t, closed, "no turn limit is set, so nothing is closed")
	}
}
