//go:build integration

package handlers_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

func TestTakeOver_FinishedAutoRunBecomesAPinnedHandsOnResume(t *testing.T) {
	e, tasks := runEnv(t)
	// B is told apart by pairing it second, not by list order: both runners
	// can be made in the same millisecond.
	tokA := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tokA))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	require.Len(t, rs, 1)
	machineA := rs[0].ID
	tokB := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tokB))
	rs, err = e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	require.Len(t, rs, 2)
	machineB := rs[0].ID
	if machineB == machineA {
		machineB = rs[1].ID
	}
	task := tasks.add("HERO-1")
	now := time.Now()
	auto := &model.Run{
		TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeAuto, Repos: []string{"tggo/iamhero.dev"},
		State: model.RunCleaned, SessionID: "5a676e6b-cbf8-4ad2-8809-f116fef4ef2f", RunnerID: &machineB, RunnerName: "b",
		CreatedAt: now, UpdatedAt: now,
	}
	require.NoError(t, lastRuns.Create(context.Background(), auto))

	_, line := e.do(t, formReq(http.MethodGet, "/tasks/"+task.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, line, `id="task-runs-takeover"`)
	require.Contains(t, line, "as your own claude", "the button says whose claude it is")

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+bson.NewObjectID().Hex()+"/takeover", nil, "alice"))
	require.NotEqual(t, http.StatusOK, code, body)

	// A login of the other machine cannot take over a session that is not there.
	_, body = e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+auto.ID.Hex()+"/takeover", url.Values{"profile": {machineA.Hex() + ":work"}}, "alice"))
	require.Contains(t, body, "belongs to another machine than the one that ran the agent")
	code, _ = e.lease(t, tokB)
	require.Equal(t, http.StatusNoContent, code, "nothing was queued")

	code, body = e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+auto.ID.Hex()+"/takeover", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	code, _ = e.lease(t, tokA)
	require.Equal(t, http.StatusNoContent, code, "only the machine with the session gets it")
	_, run := e.lease(t, tokB)
	require.Equal(t, model.ModeHandsOn, run.Mode)
	require.True(t, run.TakeOver)
	require.Equal(t, auto.SessionID, run.ResumeSession)
}

func TestTakeOver_RefusesScratchAndHandsOnRuns(t *testing.T) {
	e, tasks := runEnv(t)
	task := tasks.add("HERO-1")
	r := bson.NewObjectID()
	now := time.Now()
	for _, run := range []*model.Run{
		{TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeAuto, State: model.RunCleaned, SessionID: "s1", RunnerID: &r, CreatedAt: now, UpdatedAt: now},
		{TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeHandsOn, Repos: []string{"a/b"}, State: model.RunCleaned, SessionID: "s2", RunnerID: &r, CreatedAt: now, UpdatedAt: now},
	} {
		require.NoError(t, lastRuns.Create(context.Background(), run))
		_, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+run.ID.Hex()+"/takeover", nil, "alice"))
		require.Contains(t, body, `class="t-form-error"`, "the refusal is shown to the owner")
	}
}

// A take-over uses the agent run's repos (not the task's tags now), and a
// resume of it stays a take-over (HERO-206 review).
func TestTakeOver_ResumeStaysATakeOverWithTheRunsRepos(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, tok))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	machine := rs[0].ID
	task := tasks.add("HERO-1") // its repo: tag was removed since the agent run
	now := time.Now()
	auto := &model.Run{TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeAuto, Repos: []string{"tggo/iamhero.dev"},
		State: model.RunCleaned, SessionID: "5a676e6b-cbf8-4ad2-8809-f116fef4ef2f", RunnerID: &machine, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, lastRuns.Create(context.Background(), auto))

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+auto.ID.Hex()+"/takeover", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, take := e.lease(t, tok)
	require.True(t, take.TakeOver)
	require.Equal(t, []string{"tggo/iamhero.dev"}, take.Repos, "the agent run's repos")
	for _, st := range []string{model.RunRunning, model.RunExited, model.RunCleaned} {
		e.report(t, tok, take.ID, st)
	}
	takeID, err := bson.ObjectIDFromHex(take.ID)
	require.NoError(t, err)
	require.NoError(t, lastRuns.Set(context.Background(), "alice", takeID, bson.D{{Key: "sessionID", Value: auto.SessionID}}))

	code, body = e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/"+take.ID+"/resume", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, again := e.lease(t, tok)
	require.True(t, again.TakeOver, "the resume of a take-over is one too")
	require.Equal(t, []string{"tggo/iamhero.dev"}, again.Repos)
}
