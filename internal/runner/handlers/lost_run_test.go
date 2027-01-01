package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/temporal"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

// A run that an orchestrator started loses its agent, or its computer. Nobody
// comes: the hub ends it, and its place is free.
func TestLostRunOfAnOrchestratorEnds(t *testing.T) {
	for _, silent := range []bool{false, true} {
		t.Run(map[bool]string{false: "agent process", true: "computer"}[silent], func(t *testing.T) {
			e, tasks := runEnv(t)
			expectChecks()
			token := e.pairAs(t, "alice")
			task := tasks.add("DEMO-1")
			queueAuto(t, task)
			req := jsonReq(proto.PathLease, "{}", token)
			req.Header.Set(proto.LeaseHeader, "0")
			resp, err := e.app.Test(req, dockertool.RequestLimit)
			require.NoError(t, err)
			var grant proto.Run
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&grant))
			require.NoError(t, resp.Body.Close())
			id, err := bson.ObjectIDFromHex(grant.ID)
			require.NoError(t, err)
			ctx := t.Context()
			set := func(key string, value any) {
				require.NoError(t, lastRuns.Set(ctx, "alice", id, bson.D{{Key: key, Value: value}}))
			}
			set("slot", "executor-1")
			report := func(state, issue string) {
				body := fmt.Sprintf(`{"keeperSession":true,"sessionID":"0a1b2c3d-1111-4222-8333-444455556666","state":%q,"keeperIssue":%q}`, state, issue)
				req := jsonReq(fmt.Sprintf(proto.PathReportFmt, grant.ID), body, token)
				req.Header.Set(proto.LeaseHeader, "1")
				resp, rerr := e.app.Test(req, dockertool.RequestLimit)
				require.NoError(t, rerr)
				require.NoError(t, resp.Body.Close())
				require.Equal(t, http.StatusOK, resp.StatusCode)
			}
			ended := 0
			activity := temporal.NewActivities(lastRuns, newRevocations(t).store)
			activity.OnEnd(func(context.Context, string, bson.ObjectID) error { ended++; return nil })
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestActivityEnvironment()
			env.RegisterActivity(activity.Check)
			check := func() (*model.Run, bool) {
				val, cerr := env.ExecuteActivity(activity.Check, temporal.Input{TenantID: "alice", RunID: grant.ID})
				require.NoError(t, cerr)
				var res temporal.CheckResult
				require.NoError(t, val.Get(&res))
				run, gerr := lastRuns.Get(ctx, "alice", id)
				require.NoError(t, gerr)
				return run, res.Over
			}

			report(model.RunRunning, "")
			if silent {
				set("lastBeatAt", utc.Now().Add(-model.ReadoptionTimeout))
			} else {
				report(model.RunPreparing, model.KeeperLost)
			}
			run, over := check()
			require.False(t, over, "a person has time")
			require.NotNil(t, run.LostAt)
			require.WithinDuration(t, utc.Now(), *run.LostAt, time.Minute)

			// A hub from before the time was kept lost the run an hour ago.
			set(model.LostAtField, nil)
			set("updatedAt", utc.Now().Add(-time.Hour))
			if !silent {
				report(model.RunPreparing, model.KeeperLost)
			}
			run, over = check()
			require.False(t, over, "a person has time, from now on")
			require.NotNil(t, run.LostAt)
			require.WithinDuration(t, utc.Now(), *run.LostAt, time.Minute)
			set(model.LostAtField, run.LostAt.Add(-time.Minute))
			next, over := check()
			require.False(t, over)
			require.Equal(t, run.LostAt.Add(-time.Minute), *next.LostAt, "the next check does not start the time anew")

			before := utc.Now().Add(-model.AnswerTime)
			set(model.LostAtField, before)
			if !silent {
				report(model.RunPreparing, model.KeeperLost)
				run, err = lastRuns.Get(ctx, "alice", id)
				require.NoError(t, err)
				require.WithinDuration(t, before, *run.LostAt, time.Second, "a heartbeat does not start the time anew")
			}
			run, over = check()
			require.True(t, over)
			require.Equal(t, 1, ended)
			require.Equal(t, model.RunFailed, run.State)
			require.Contains(t, run.Reason, "nobody came within 15 minutes")
			require.False(t, model.IsLive(run.State))
			taken := lastMem.which(func(r *model.Run) bool { return r.Slot == "executor-1" && r.Live })
			require.Empty(t, taken, "its place is free")
		})
	}
}
