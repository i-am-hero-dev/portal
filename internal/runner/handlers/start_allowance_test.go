package handlers_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A second start of a task whose run is live is refused by the database, and
// the day's count stays at the one run that was queued.
func TestStart_LiveRunKeepsTheDaysCount(t *testing.T) {
	_, tasks := runEnv(t)
	tk := tasks.add("DEMO-1")
	plan := newCountPlan(t)
	lastService.SetEntitlements(plan.store)
	ctx := tenant.Set(context.Background(), "alice")

	_, err := lastService.StartHandsOn(ctx, tk.ID.Hex())
	require.NoError(t, err)
	require.EqualValues(t, 1, plan.spent.Load())

	_, err = lastService.StartHandsOn(ctx, tk.ID.Hex())
	require.ErrorIs(t, err, runner.ErrRunLive)
	require.EqualValues(t, 1, plan.spent.Load())
}

// The workflow's start fails late. A run that a runner took and began in the
// meantime is ended, but it stays counted; one that nobody took is given back.
func TestStart_LateWorkflowFailureCountsARunThatBegan(t *testing.T) {
	for name, taken := range map[string]bool{"a runner took it": true, "nobody took it": false} {
		for _, scheduled := range []bool{false, true} {
			t.Run(name+map[bool]string{true: ", scheduled", false: ", from the page"}[scheduled], func(t *testing.T) {
				e, tasks := runEnv(t)
				tok := e.pairAs(t, "alice")
				code, body := e.do(t, jsonReq(proto.PathHello, `{"version":"1","modes":["hands-on"],"startFolder":true}`, tok))
				require.Equal(t, http.StatusOK, code, body)
				tk, ctx, plan := tasks.add("DEMO-1"), tenant.Set(context.Background(), "alice"), newCountPlan(t)
				late := lateFailure(t, func() {
					if taken {
						_, r := e.lease(t, tok)
						require.NotEmpty(t, r.ID)
						code, _ := e.report(t, tok, r.ID, model.RunRunning)
						require.Equal(t, http.StatusOK, code)
					}
				})
				var err error
				if scheduled {
					active, ferr := e.store.FindActive(ctx)
					require.NoError(t, ferr)
					st := &service.ScheduledStart{Runs: lastRuns, Runners: e.store, Workflows: late, Plan: plan.store, Log: zap.NewNop(), Now: utc.Now}
					_, err = st.Start(ctx, tk, &runner.ScheduledStartInput{ID: bson.NewObjectID(), Machine: active[0].Name, Folder: "/work", Prompt: "run", Person: "alice"})
				} else {
					rs, nerr := service.NewRuns(service.RunConfig{Runs: lastRuns, Tasks: tasks.store, Available: everyTaskAvailable(t), Workflows: late, Log: zap.NewNop()})
					require.NoError(t, nerr)
					rs.SetEntitlements(plan.store)
					_, err = rs.StartHandsOn(ctx, tk.ID.Hex())
				}
				require.Error(t, err)
				require.EqualValues(t, map[bool]int{true: 1, false: 0}[taken], plan.spent.Load())
				runs, err := lastRuns.ListByTask(ctxFor("alice"), tk.ID, 5)
				require.NoError(t, err)
				require.Len(t, runs, 1)
				require.Equal(t, model.RunFailed, runs[0].State)
			})
		}
	}
}

// lateFailure is a workflow service that fails to start after meanwhile has run.
func lateFailure(t *testing.T, meanwhile func()) *mocks.Workflows {
	t.Helper()
	m := mocks.NewWorkflows(t)
	m.EXPECT().StartRun(anything, anything).RunAndReturn(func(context.Context, *model.Run) error {
		meanwhile()
		return errors.New("temporal: deadline exceeded")
	})
	m.EXPECT().Signal(anything, anything).Return(nil).Maybe()
	return m
}
