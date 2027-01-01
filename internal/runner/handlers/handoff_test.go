package handlers_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const handoffSession = "1b9e2b7a-4c1d-4e8f-9a2b-3c4d5e6f7a8b"

// handoffEnv is a hosted session that works on a paired machine.
func handoffEnv(t *testing.T, herdr string) (e *env, tok, base string, r *model.Run, report func(epoch, state, folder string) (int, proto.ReportReply)) {
	t.Helper()
	e, tasks := runEnv(t)
	tok, base, r, report = handoffOn(t, e, tasks, herdr)
	return e, tok, base, r, report
}

// handoffOn starts that session in an environment that is already built.
func handoffOn(t *testing.T, e *env, tasks *taskBook, herdr string) (tok, base string, r *model.Run, report func(epoch, state, folder string) (int, proto.ReportReply)) {
	t.Helper()
	tok = e.pairAs(t, "alice")
	e.do(t, jsonReq("/api/runner/v1/hello", strings.Replace(helloOK, `"name":"herdr","level":"ok"`, `"name":"herdr","level":"`+herdr+`"`, 1), tok))
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	task := tasks.add("DEMO-1")
	now := utc.Now()
	r = &model.Run{
		TenantID: "alice", TaskID: task.ID, TaskKey: task.Key, Mode: model.ModeAuto, Pipeline: model.SessionPipeline, Repos: []string{"acme/shop"},
		State: model.RunRunning, SessionID: handoffSession, RunnerID: &rs[0].ID, RunnerName: "studio", KeeperSession: true, LeaseEpoch: 4,
		Confirmed: true, CreatedAt: now, UpdatedAt: now, LastBeatAt: &now,
	}
	require.NoError(t, lastRuns.Create(context.Background(), r))
	base = "/tasks/" + task.ID.Hex() + "/runs"
	report = func(epoch, state, folder string) (int, proto.ReportReply) {
		req := jsonReq("/api/runner/v1/runs/"+r.ID.Hex()+"/report", `{"keeperSession":true,"sessionID":"`+handoffSession+`","state":"`+state+`","folder":"`+folder+`"}`, tok)
		req.Header.Set(proto.LeaseHeader, epoch)
		code, body := e.do(t, req)
		return code, proto.ReportReply{Cancel: strings.Contains(body, `"cancel":true`)}
	}
	return tok, base, r, report
}

// Take over lets the turn end. The session is released in one write, with a
// new epoch, and only then opens for the owner on the same machine.
func TestHandoff_ReleasedThenOpenedOnItsMachine(t *testing.T) {
	e, tok, base, r, report := handoffEnv(t, "ok")
	_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.Contains(t, line, "Take over after this turn")

	code, line := e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	require.Equal(t, http.StatusOK, code, line)
	require.Contains(t, line, "when this turn ends")
	_, rep := report("4", model.RunRunning, "")
	require.False(t, rep.Cancel, "the agent finishes its turn")
	report("4", model.RunExited, "")
	code, _ = e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code, "not before the runner let go")

	code, _ = report("4", model.RunCleaned, "/data/runs/"+r.ID.Hex())
	require.Equal(t, http.StatusOK, code)
	require.EqualValues(t, 5, stored(t, r).LeaseEpoch)
	code, _ = report("4", model.RunRunning, "")
	require.NotEqual(t, http.StatusOK, code, "the old grant writes nothing more")
	require.Equal(t, model.RunCleaned, stored(t, r).State)

	_, take := e.lease(t, tok)
	require.True(t, take.TakeOver)
	require.Equal(t, model.ModeHandsOn, take.Mode)
	require.Equal(t, handoffSession, take.ResumeSession)
	require.Empty(t, take.Repos, "it worked in its own folder, not in the task's repo")
	require.Len(t, lastMem.which(func(r *model.Run) bool { return r.TakeOver }), 1)
}

// A session that worked in a copy of the repo is opened in it: the runner is
// told the repo, and that the copy was a hosted session's. Its task does not go
// to review while a person takes it over.
func TestHandoff_OpensTheCopyOfTheRepo(t *testing.T) {
	e, tok, base, r, report := handoffEnv(t, "ok")
	_, take := e.lease(t, tok)
	require.Empty(t, take.ID)
	e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	report("4", model.RunExited, "")
	req := jsonReq("/api/runner/v1/runs/"+r.ID.Hex()+"/handover", `{}`, tok)
	req.Header.Set(proto.LeaseHeader, "4")
	code, body := e.do(t, req)
	require.Less(t, code, 300, body)
	require.False(t, stored(t, r).HandedOver)
	report("4", model.RunCleaned, "/data/runs/DEMO-1/shop")

	_, take = e.lease(t, tok)
	require.True(t, take.TakeOver)
	require.True(t, take.HostedCopy)
	require.Equal(t, []string{"acme/shop"}, take.Repos)
	require.Equal(t, handoffSession, take.ResumeSession)
}

func TestHandoff_EndedSession(t *testing.T) {
	for _, kept := range []string{"/data/runs/x", ""} {
		e, tok, base, r, report := handoffEnv(t, "ok")
		report("4", model.RunExited, "")
		report("4", model.RunCleaned, kept)
		_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
		_, answer := e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
		code, take := e.lease(t, tok)
		if kept != "" {
			require.Contains(t, line, "Take over in herdr")
			require.Equal(t, handoffSession, take.ResumeSession)
			continue
		}
		require.NotContains(t, line, `id="task-runs-takeover"`)
		require.Contains(t, answer, "was not kept on studio")
		require.Equal(t, http.StatusNoContent, code, "no empty session")
	}
}

// The owner asked, but this runner deletes the conversation: the run says so.
func TestHandoff_AskedButNotKept(t *testing.T) {
	e, tok, base, r, report := handoffEnv(t, "ok")
	e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	report("4", model.RunExited, "")
	report("4", model.RunCleaned, "")
	code, _ := e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code)
	require.Contains(t, stored(t, r).Reason, "not kept on studio")
}

// A machine without a terminal: the owner reads why, the agent goes on.
func TestHandoff_RefusedWithoutATerminal(t *testing.T) {
	e, tok, base, r, report := handoffEnv(t, "warn")
	_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.NotContains(t, line, `id="task-runs-takeover"`)
	require.Contains(t, line, "where herdr does not work")
	_, answer := e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	require.Contains(t, answer, "where herdr does not work")
	require.False(t, stored(t, r).TakeOverAfter)
	report("4", model.RunExited, "")
	report("4", model.RunCleaned, "/data/runs/x")
	code, _ := e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code, "no session is opened")
}

// A session that lost its agent has no turn to finish: it is stopped.
func TestHandoff_LostAgentIsStopped(t *testing.T) {
	e, _, base, r, _ := handoffEnv(t, "ok")
	require.NoError(t, lastRuns.Set(context.Background(), "alice", r.ID, bson.D{{Key: "state", Value: model.RunPreparing}, {Key: "keeperIssue", Value: model.KeeperLost}}))
	_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.Contains(t, line, "Stop and take over")
	e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	require.True(t, stored(t, r).CancelRequested)
}
