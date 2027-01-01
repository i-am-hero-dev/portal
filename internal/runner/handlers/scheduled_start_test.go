package handlers_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A scheduled message without a live session becomes one hands-on run on the
// saved computer, with the folder and the prompt on its lease.
func TestScheduledStart_QueuesOneRunForTheSavedComputer(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	tk := tasks.add("DEMO-1")
	ctx := tenant.Set(context.Background(), "alice")
	plan := newCountPlan(t)
	st := &service.ScheduledStart{Runs: lastRuns, Runners: e.store, Workflows: quietWorkflows(t), Plan: plan.store, Log: zap.NewNop(), Now: utc.Now}
	active, err := e.store.FindActive(ctx)
	require.NoError(t, err)
	in := &runner.ScheduledStartInput{ID: bson.NewObjectID(), Machine: active[0].Name, Folder: "/work/import", Prompt: "run the job", Person: "alice"}

	_, err = st.Start(ctx, tk, in)
	require.Error(t, err, "this runner never said it can open a given folder")
	code, body := e.do(t, jsonReq(proto.PathHello, `{"version":"1","modes":["test","hands-on"],"startFolder":true}`, tok))
	require.Equal(t, http.StatusOK, code, body)

	on, err := st.Start(ctx, tk, in)
	require.NoError(t, err)
	require.Equal(t, active[0].Name, on)
	require.EqualValues(t, 1, plan.spent.Load())
	on, err = st.Start(ctx, tk, in)
	require.NoError(t, err, "the same message again finds its run")
	require.Equal(t, active[0].Name, on)
	other := *in
	other.ID = bson.NewObjectID()
	_, err = st.Start(ctx, tk, &other)
	require.ErrorIs(t, err, runner.ErrRunLive, "another message for the busy task")
	require.EqualValues(t, 1, plan.spent.Load(), "only the queued run is counted")
	where, ok, err := st.Started(ctx, "alice", in.ID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, on, where)
	_, ok, err = st.Started(ctx, "bob", in.ID)
	require.NoError(t, err)
	require.False(t, ok, "another tenant's run is not seen")

	_, got := e.lease(t, tok)
	require.Equal(t, in.ID.Hex(), got.ID)
	require.Equal(t, model.ModeHandsOn, got.Mode)
	require.Equal(t, &proto.Start{Folder: "/work/import", Prompt: "run the job"}, got.Start)
	require.Empty(t, got.Repos)

	e.report(t, tok, got.ID, model.RunRunning)
	e.report(t, tok, got.ID, model.RunExited)
	e.report(t, tok, got.ID, model.RunCleaned)
	code, body = e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/"+got.ID+"/resume", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, again := e.lease(t, tok)
	require.NotEmpty(t, again.ResumeSession)
	require.Equal(t, "/work/import", again.Start.Folder, "the session is filed under that folder")
}

// Deliveries at the same moment: one run and one use of the allowance.
func TestScheduledStart_AtOnceQueuesAndCountsOne(t *testing.T) {
	for name, sameMessage := range map[string]bool{"one message": true, "several messages": false} {
		t.Run(name, func(t *testing.T) {
			e, tasks := runEnv(t)
			tok := e.pairAs(t, "alice")
			tk := tasks.add("DEMO-1")
			ctx := tenant.Set(context.Background(), "alice")
			code, body := e.do(t, jsonReq(proto.PathHello, `{"version":"1","modes":["hands-on"],"startFolder":true}`, tok))
			require.Equal(t, http.StatusOK, code, body)
			active, err := e.store.FindActive(ctx)
			require.NoError(t, err)
			plan := newCountPlan(t)
			st := &service.ScheduledStart{Runs: lastRuns, Runners: e.store, Workflows: quietWorkflows(t), Plan: plan.store, Log: zap.NewNop(), Now: utc.Now}

			const n = 8
			id, errs := bson.NewObjectID(), make([]error, n)
			var wg sync.WaitGroup
			for i := range n {
				in := &runner.ScheduledStartInput{ID: id, Machine: active[0].Name, Folder: "/work/import", Prompt: "run the job", Person: "alice"}
				if !sameMessage {
					in.ID = bson.NewObjectID()
				}
				wg.Go(func() { _, errs[i] = st.Start(ctx, tk, in) })
			}
			wg.Wait()
			started := 0
			for _, err := range errs {
				if err == nil {
					started++
					continue
				}
				require.ErrorIs(t, err, runner.ErrRunLive)
			}
			want := 1
			if sameMessage {
				want = n
			}
			require.Equal(t, want, started)
			require.EqualValues(t, 1, plan.spent.Load())
			runs, err := lastRuns.ListByTask(ctxFor("alice"), tk.ID, 5)
			require.NoError(t, err)
			require.Len(t, runs, 1)
		})
	}
}
