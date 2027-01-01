package service_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	runnersvc "iamhero.dev/internal/runner/service"
	tagmocks "iamhero.dev/internal/runner/tags/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// gate is an orchestrator that answers MayRun with err.
func gate(t *testing.T, err error) *svcmocks.RunGate {
	g := svcmocks.NewRunGate(t)
	g.EXPECT().MayRun(mock.Anything, mock.Anything).Return(err).Once()
	return g
}

// queued has the queue hand out q once, to a runner that says it orchestrates.
func (o *orch) queued(q *model.Run, orchestrates bool) {
	a := mock.Anything
	o.store.EXPECT().OldestQueued(a, "alice", "alice", a, a, a, false, orchestrates).Return(q, nil).Once()
	o.store.EXPECT().LoginLimit(a, a, a).Return(nil, nil).Maybe()
}

func TestLease_AnOrchestratorGetsATokenOfItsProject(t *testing.T) {
	o := newOrch(t)
	q, rn := o.orchestratorRun(), o.machines[0]
	o.queued(q, true)
	a := mock.Anything
	o.store.EXPECT().Lease(a, "alice", q.ID, rn.ID, "studio", a, a).Return(q, nil).Once()
	o.store.EXPECT().SetIfLive(a, "alice", q.ID, a).Return(true, nil).Once()
	o.store.EXPECT().Set(a, "alice", q.ID, a).Return(nil).Maybe()
	o.flows.EXPECT().Signal(a, q).Return(nil).Once()
	tokens := svcmocks.NewRunTokens(t) // a token of a task is not asked for: it would fail the test
	tokens.EXPECT().MintOrchestrator(a, a).RunAndReturn(func(_ context.Context, in *apitoken.OrchestratorTokenInput) (string, time.Time, error) {
		assert.Equal(t, apitoken.OrchestratorTokenInput{TenantID: "alice", UserID: "alice", RunID: q.ID.Hex(), ProjectID: o.task.ProjectID.Hex(), ProjectKey: "DEMO"}, *in)
		return "project-token", utc.Now().Add(time.Hour), nil
	}).Once()
	s := o.runs()
	s.SetTokens(tokens)
	s.SetOrchestratorGate(gate(t, nil))
	r, err := s.Lease(o.ctx, rn, 0, false)
	require.NoError(t, err)
	assert.Equal(t, "project-token", r.MCPToken)
	assert.Nil(t, r.Goal, "the goal is in the message, not a task to work on")
}

// idLister is named so that the embedded mock does not shadow its own method.
type idLister = svcmocks.RunTokenIDs

// listingTokens mints tokens and lists their ids, as the token service does.
type listingTokens struct {
	*svcmocks.RunTokens
	*idLister
}

// The ids are kept on the run, so that what was done with a token is still known when the
// token is gone. After a relaunch the first one may be deleted already: it stays.
func TestLease_KeepsTheTokenIDsOfAnOrchestrator(t *testing.T) {
	for name, c := range map[string]struct{ before, listed, want []string }{
		"the first launch": {listed: []string{"first"}, want: []string{"first"}},
		"a relaunch":       {before: []string{"first"}, listed: []string{"second"}, want: []string{"second", "first"}},
		"both still there": {before: []string{"first"}, listed: []string{"first", "second"}, want: []string{"first", "second"}},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrch(t)
			q, rn := o.orchestratorRun(), o.machines[0]
			q.Orchestrator.TokenIDs = c.before
			o.queued(q, true)
			a := mock.Anything
			expires := utc.Now().Add(time.Hour)
			o.store.EXPECT().Lease(a, "alice", q.ID, rn.ID, "studio", a, a).Return(q, nil).Once()
			o.store.EXPECT().SetIfLive(a, "alice", q.ID, bson.D{
				{Key: "tokenState", Value: model.TokenIssued}, {Key: "tokenExpiresAt", Value: expires}, {Key: "orchestrator.tokenIDs", Value: c.want},
			}).Return(true, nil).Once()
			o.store.EXPECT().Set(a, "alice", q.ID, a).Return(nil).Maybe()
			o.flows.EXPECT().Signal(a, q).Return(nil).Once()
			tokens := listingTokens{svcmocks.NewRunTokens(t), svcmocks.NewRunTokenIDs(t)}
			tokens.RunTokens.EXPECT().MintOrchestrator(a, a).Return("project-token", expires, nil).Once()
			tokens.idLister.EXPECT().RunTokenIDs(a, "alice", q.ID.Hex()).Return(c.listed, nil).Once()
			s := o.runs()
			s.SetTokens(tokens)
			s.SetOrchestratorGate(gate(t, nil))
			_, err := s.Lease(o.ctx, rn, 0, false)
			require.NoError(t, err)
		})
	}
}

// A pause, or a spent budget, while the run waits for its machine holds it back.
func TestLease_APausedOrchestratorIsNotHandedOut(t *testing.T) {
	o := newOrch(t)
	q := o.orchestratorRun()
	o.queued(q, true)
	a := mock.Anything
	o.store.EXPECT().OldestQueued(a, a, a, a, a, a, a, a).Return(nil, runner.ErrRunNotFound).Once()
	o.store.EXPECT().SetIfQueued(a, "alice", q.ID, a).RunAndReturn(func(context.Context, string, bson.ObjectID, bson.D) (bool, error) { return true, nil }).Once()
	o.flows.EXPECT().Signal(a, q).Return(nil).Once()
	s := o.runs()
	s.SetOrchestratorGate(gate(t, errx.Conflict("the orchestrator of this project is paused")))
	_, err := s.Lease(o.ctx, o.machines[0], 0, false)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
	assert.Equal(t, model.RunFailed, q.State)
	assert.Contains(t, q.Reason, "paused")
}

// The queue is asked with what the machine can do now: one that went back to a
// runner without orchestrators is not given such a run.
func TestLease_AsksWhetherTheRunnerOrchestrates(t *testing.T) {
	o := newOrch(t)
	rn := o.machines[0]
	rn.Status.Orchestrates = false
	o.store.EXPECT().OldestQueued(mock.Anything, "alice", "alice", rn.ID, mock.Anything, mock.Anything, false, false).Return(nil, runner.ErrRunNotFound).Once()
	_, err := o.runs().Lease(o.ctx, rn, 0, false)
	require.ErrorIs(t, err, runner.ErrRunNotFound)
}

func TestStopOrchestrator(t *testing.T) {
	a := mock.Anything
	for name, c := range map[string]struct {
		state string
		then  func(o *orch, r *model.Run)
	}{
		"no machine took it": {model.RunQueued, func(o *orch, r *model.Run) {
			o.store.EXPECT().SetIfQueued(a, "alice", r.ID, a).Return(true, nil).Once()
			o.flows.EXPECT().Signal(a, r).Return(nil).Once()
		}},
		"its computer is away": {model.RunOffline, func(o *orch, r *model.Run) {
			o.store.EXPECT().SetIfOffline(a, r, a).Return(true, nil).Once()
			o.flows.EXPECT().Signal(a, r).Return(nil).Once()
		}},
		"it runs": {model.RunRunning, func(o *orch, r *model.Run) {
			o.store.EXPECT().StopLive(a, "alice", r.ID, a).Return(true, nil).Once()
		}},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOrch(t)
			r := o.orchestratorRun()
			r.State = c.state
			o.store.EXPECT().Get(a, "alice", r.ID).Return(r, nil).Once()
			c.then(o, r)
			ctx := actor.Set(o.ctx, actor.Actor{ID: "alice", Type: actor.TypeUser})
			require.NoError(t, o.runs().StopOrchestrator(ctx, r.ID))
		})
	}
	t.Run("a run that works on a task is none", func(t *testing.T) {
		o := newOrch(t)
		r := o.orchestratorRun()
		r.Orchestrator = nil
		o.store.EXPECT().Get(a, "alice", r.ID).Return(r, nil).Once()
		require.ErrorIs(t, o.runs().StopOrchestrator(o.ctx, r.ID), runner.ErrRunNotFound)
	})
}

// Nobody is there to say yes to what a template asks for.
func TestStartExecutor_TemplateTheOwnerDidNotApprove(t *testing.T) {
	o := newOrch(t)
	o.task.Tags = append(o.task.Tags, taskmodel.TagPair{Key: "template", Value: "sync"})
	o.task.TagHistory = []taskmodel.TagChange{{Key: "template", Value: "sync", By: "you", At: utc.Now()}}
	templates := tagmocks.NewTemplateLister(t)
	templates.EXPECT().List(mock.Anything, mock.Anything).Return([]proto.VerifyTemplate{{Name: "sync", Secrets: []string{"API_TOKEN"}}}, nil)
	s := o.runs()
	s.SetTemplates(templates)
	x := runnersvc.ExecutorRuns{Runs: s, Hosts: o.hosts}
	start := func() error {
		return x.StartExecutor(o.ctx, &runner.ExecutorStart{ID: bson.NewObjectID(), Task: o.task, Slot: "executor-1"})
	}
	require.ErrorContains(t, start(), "has not approved")
	o.task.RunApproval = &taskmodel.RunApproval{By: "bob", Template: "sync", Secrets: []string{"API_TOKEN"}}
	require.ErrorContains(t, start(), "has not approved", "another member's yes is not for alice's machine")
	o.task.RunApproval.By = "alice"
	made := o.stores(nil, nil)
	o.flows.EXPECT().StartRun(mock.Anything, mock.Anything).Return(nil).Once()
	require.NoError(t, start())
	assert.Equal(t, "executor-1", (*made)[0].Slot)
}

// The same for the run an orchestrator starts: with no workflow it ends and costs no use.
func TestStartExecutor_WithoutAWorkflowNothingStaysLive(t *testing.T) {
	o := newOrch(t)
	plan := svcmocks.NewRunAllowance(t)
	plan.EXPECT().Reserve(mock.Anything, mock.Anything).Return(func(context.Context) { o.unspent++ }, nil).Once()
	made := o.stores(nil, nil)
	a := mock.Anything
	o.flows.EXPECT().StartRun(a, a).Return(errors.New("no temporal")).Once()
	o.store.EXPECT().SetIfQueued(a, "alice", a, a).Return(true, nil).Once()
	o.flows.EXPECT().Signal(a, a).Return(nil).Once()
	s := o.runs()
	s.SetEntitlements(plan)
	x := runnersvc.ExecutorRuns{Runs: s, Hosts: o.hosts}
	err := x.StartExecutor(o.ctx, &runner.ExecutorStart{ID: bson.NewObjectID(), Task: o.task, Slot: "executor-1"})
	require.ErrorContains(t, err, "no temporal")
	assert.Equal(t, model.RunFailed, (*made)[0].State)
	assert.Equal(t, 1, o.unspent)
}
