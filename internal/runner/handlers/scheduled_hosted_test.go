package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A computer without herdr that hosts sessions gets one hosted session, in the
// saved folder and with the message as its first prompt.
func TestScheduledStart_HostedWhereThereIsNoHerdr(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	tk := tasks.add("DEMO-1")
	ctx := tenant.Set(context.Background(), "alice")
	plan := newCountPlan(t)
	goal := svcmocks.NewGoalBuilder(t)
	goal.EXPECT().Build(anything, tk).Return("the rules", nil)
	st := &service.ScheduledStart{Runs: lastRuns, Runners: e.store, Workflows: quietWorkflows(t), Plan: plan.store, Goals: goal, Log: zap.NewNop(), Now: utc.Now}
	active, err := e.store.FindActive(ctx)
	require.NoError(t, err)
	in := &runner.ScheduledStartInput{ID: bson.NewObjectID(), Machine: active[0].Name, Folder: "/srv/import", Prompt: "run the job", Person: "alice"}
	hello := func(body string) {
		code, answer := e.do(t, jsonReq(proto.PathHello, body, tok))
		require.Equal(t, http.StatusOK, code, answer)
	}

	hello(`{"version":"1","modes":["test","auto"],"pipelines":["auto@v1","claude-session@v1"],"startFolder":true}`)
	_, err = st.Start(ctx, tk, in)
	require.ErrorContains(t, err, "too old", "it would ignore the folder and the message")
	require.Zero(t, plan.spent.Load())

	hello(`{"version":"2","modes":["test","auto"],"pipelines":["auto@v1","claude-session@v1"],"startFolder":true,"startHosted":true}`)
	for range 2 { // the second delivery finds the run
		on, serr := st.Start(ctx, tk, in)
		require.NoError(t, serr)
		require.Equal(t, active[0].Name, on)
	}
	require.EqualValues(t, 1, plan.spent.Load())
	runs, err := lastRuns.ListByTask(ctxFor("alice"), tk.ID, 5)
	require.NoError(t, err)
	require.Len(t, runs, 1, "it shows as a run on the task")

	_, got := e.lease(t, tok)
	require.Equal(t, in.ID.Hex(), got.ID)
	require.Equal(t, model.ModeAuto, got.Mode)
	require.Equal(t, model.SessionPipeline, got.Pipeline)
	require.Equal(t, &proto.Start{Folder: "/srv/import", Prompt: "run the job"}, got.Start)
	require.Equal(t, &proto.SessionGoal{Version: 1, Text: "the rules"}, got.Goal)
	require.Empty(t, got.Repos)
	require.False(t, got.Danger, "it asks before it acts")
}
