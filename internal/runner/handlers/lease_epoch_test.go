package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/temporal"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func TestKeeperLeaseEpoch(t *testing.T) {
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
	require.EqualValues(t, 1, grant.LeaseEpoch)
	id, err := bson.ObjectIDFromHex(grant.ID)
	require.NoError(t, err)
	report := func(epoch, state string, want int) {
		t.Helper()
		req := jsonReq(fmt.Sprintf(proto.PathReportFmt, grant.ID), fmt.Sprintf(`{"keeperSession":true,"state":%q}`, state), token)
		if epoch != "" {
			req.Header.Set(proto.LeaseHeader, epoch)
		}
		resp, requestErr := e.app.Test(req, dockertool.RequestLimit)
		require.NoError(t, requestErr)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, want, resp.StatusCode)
		if want == http.StatusConflict {
			require.Equal(t, "stale", resp.Header.Get(proto.LeaseHeader))
		}
	}
	report("1", model.RunRunning, http.StatusOK)
	report("", model.RunExited, http.StatusConflict)
	report("2", model.RunExited, http.StatusConflict)
	report("1", model.RunPreparing, http.StatusOK)
	ctx := context.Background()
	live, err := lastRuns.Get(ctx, "alice", id)
	require.NoError(t, err)
	require.Equal(t, model.RunRunning, live.State)
	require.Equal(t, grant.LeaseEpoch, live.LeaseEpoch)
	require.True(t, live.KeeperSession)
	require.NoError(t, lastRuns.Set(ctx, "alice", id, bson.D{{Key: "lastBeatAt", Value: utc.Now().Add(-model.ReadoptionTimeout)}}))
	report("1", model.RunPreparing, http.StatusConflict)
	tokens := newRevocations(t)
	activity := temporal.NewActivities(lastRuns, tokens.store)
	for range 2 {
		_, err = activity.Check(ctx, temporal.Input{TenantID: "alice", RunID: grant.ID})
		require.NoError(t, err)
	}
	report("1", model.RunExited, http.StatusConflict)
	offline, err := lastRuns.Get(ctx, "alice", id)
	require.NoError(t, err)
	require.Equal(t, model.RunOffline, offline.State)
	require.True(t, offline.Live)
	require.Equal(t, grant.LeaseEpoch+1, offline.LeaseEpoch)
	require.Equal(t, live.RunnerID, offline.RunnerID)

	require.Equal(t, []string{grant.ID}, tokens.revoked)
	require.Equal(t, model.TokenRevoked, offline.TokenState)
	path := "/tasks/" + task.ID.Hex() + "/runs"
	status, html := e.do(t, formReq(http.MethodGet, path, nil, "alice"))
	require.Equal(t, http.StatusOK, status)
	require.Contains(t, html, ">runner offline<")
	require.Contains(t, html, "task-runs-stop")
	status, html = e.do(t, formReq(http.MethodPost, path+"/"+grant.ID+"/stop", nil, "alice"))
	require.Equal(t, http.StatusOK, status, html)
	stopped, err := lastRuns.Get(ctx, "alice", id)
	require.NoError(t, err)
	require.False(t, stopped.Live)
	require.Equal(t, model.RunCancelled, stopped.State)
	result, err := activity.Check(ctx, temporal.Input{TenantID: "alice", RunID: grant.ID})
	require.NoError(t, err)
	require.True(t, result.Over)
}

func TestLeaseEpoch_LogFencedAfterRead(t *testing.T) {
	_, tasks := runEnv(t)
	expectChecks()
	task := tasks.add("DEMO-4")
	now := utc.Now()
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	r := &model.Run{TaskID: task.ID, TenantID: rn.TenantID, RunnerID: &rn.ID, KeeperSession: true, LeaseEpoch: 1, LastBeatAt: &now, State: model.RunRunning}
	ctx := proto.WithLeaseEpoch(context.Background(), 1)
	require.NoError(t, lastRuns.Create(ctx, r))
	logs := newRunLogStore(t)
	svc := service.NewRunLogs(logs, lastRuns, tasks.store, expireDuringLimit(t, r), zap.NewNop())
	require.ErrorIs(t, svc.Append(ctx, rn, r.ID.Hex(), []byte("late output"), false), runner.ErrStaleEpoch)
	_, err := logs.Get(ctx, r.TenantID, r.ID)
	require.ErrorIs(t, err, runner.ErrNoRunLog)
}

func TestOwnerStopAllowsHandsOnDelivery(t *testing.T) {
	links := newLinkLog(t)
	_, tasks := runEnvWith(t, aliceApp(t), links.store)
	task := tasks.add("DEMO-2")
	rn := &model.Runner{ID: bson.NewObjectID(), TenantID: "alice"}
	const repo = "acme/demo"
	r := &model.Run{TaskID: task.ID, TaskKey: task.Key, TenantID: rn.TenantID, RunnerID: &rn.ID, Mode: model.ModeHandsOn, LeaseEpoch: 1, State: model.RunRunning, Repos: []string{repo}}
	ctx := proto.WithLeaseEpoch(ctxFor("alice"), 1)
	require.NoError(t, lastRuns.Create(ctx, r))
	taskOpen(r.ID)
	id := r.ID.Hex()
	require.NoError(t, lastService.Stop(ctx, task.ID.Hex(), id))
	stopped, err := lastRuns.Get(ctx, r.TenantID, r.ID)
	require.NoError(t, err)
	require.True(t, stopped.CancelRequested)
	require.False(t, stopped.TaskStop)
	logs := newRunLogStore(t)
	svc := service.NewRunLogs(logs, lastRuns, tasks.store, newPostsLimit(t, 1).store, zap.NewNop())
	require.NoError(t, svc.Append(ctx, rn, id, []byte("final output"), false))
	tail, err := logs.Get(ctx, r.TenantID, r.ID)
	require.NoError(t, err)
	require.Equal(t, "final output", tail.Text)
	_, err = lastService.Report(ctx, rn, id, &runner.Report{State: model.RunExited})
	require.NoError(t, err)
	token, _, err := lastService.PushToken(ctx, rn, id, repo)
	require.NoError(t, err)
	require.NotEmpty(t, token)
	pr, err := lastService.OpenPR(ctx, rn, id, repo, "hero/"+task.Key, "main")
	require.NoError(t, err)
	require.Len(t, links.added, 1)
	saved, err := lastRuns.Get(ctx, r.TenantID, r.ID)
	require.NoError(t, err)
	require.Len(t, saved.Deliveries, 1)
	require.Equal(t, pr.PRURL, saved.Deliveries[0].PRURL)
}
