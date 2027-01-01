package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func (e *env) choose(t *testing.T, m *model.Runner) {
	t.Helper()
	code, body := e.do(t, pageReq("/settings/runners/"+m.ID.Hex()+"/mine", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
}

// runsOpened counts the hands-on runs of hosted sessions, by state.
func runsOpened(state string) int {
	return len(lastMem.which(func(r *model.Run) bool { return r.TakeOver && r.State == state }))
}

type byHand struct {
	e             *env
	tok, base     string
	agentRun      string // the hosted run that was taken over
	take          proto.Run
	first, second *model.Runner
	finish        func(proto.Run)
}

// openedByHand is a hosted session that alice opened on the first of two
// machines and closed again. finish ends the next one the same way.
func openedByHand(t *testing.T) *byHand {
	t.Helper()
	e, tok, base, r, report := handoffEnv(t, "ok")
	first, second := secondMachine(t, e, r)
	e.choose(t, first)
	report("4", model.RunExited, "")
	report("4", model.RunCleaned, "/data/runs/x")
	e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	finish := func(run proto.Run) {
		for _, st := range []string{model.RunRunning, model.RunExited, model.RunCleaned} {
			code, _ := e.report(t, tok, run.ID, st)
			require.Equal(t, http.StatusOK, code)
		}
	}
	code, take := e.lease(t, tok)
	require.Equal(t, http.StatusOK, code)
	require.True(t, take.TakeOver)
	finish(take)
	return &byHand{e: e, tok: tok, base: base, agentRun: r.ID.Hex(), take: take, first: first, second: second, finish: finish}
}

// The person moved to another computer after they had closed the session:
// Resume does not open it on the old one.
func TestHandoff_ResumeAfterTheComputerChanged(t *testing.T) {
	h := openedByHand(t)
	e, tok, base, take, first, second := h.e, h.tok, h.base, h.take, h.first, h.second
	resume := base + "/" + take.ID + "/resume"
	_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.Contains(t, line, `id="task-runs-resume"`)

	e.choose(t, second)
	_, line = e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.NotContains(t, line, `id="task-runs-resume"`)
	require.Contains(t, line, "resume the agent session: its conversation is only on ")
	require.Contains(t, line, chooseLink)
	_, answer := e.do(t, pageReq(resume, nil, "alice"))
	require.Contains(t, answer, "not resumed: ")
	require.Contains(t, answer, "your computer is set to "+second.Name)
	require.Zero(t, runsOpened(model.RunQueued))
	code, _ := e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code, "the old computer gets nothing")

	// Back at the first one it goes on, and a resume of the resume does too.
	e.choose(t, first)
	for range 2 {
		e.do(t, pageReq(base+"/"+take.ID+"/resume", nil, "alice"))
		code, take = e.lease(t, tok)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, handoffSession, take.ResumeSession)
		h.finish(take)
	}
}

// The computer changed while the run was queued, also after a runner took it
// and never confirmed: the lease checks again.
func TestHandoff_LeaseAfterTheComputerChanged(t *testing.T) {
	for _, again := range []bool{false, true} {
		h := openedByHand(t)
		e, tok, base, take, second := h.e, h.tok, h.base, h.take, h.second
		e.do(t, pageReq(base+"/"+take.ID+"/resume", nil, "alice"))
		require.Equal(t, 1, runsOpened(model.RunQueued))
		if again {
			code, lost := e.lease(t, tok)
			require.Equal(t, http.StatusOK, code)
			id, err := bson.ObjectIDFromHex(lost.ID)
			require.NoError(t, err)
			run, err := lastRuns.Get(context.Background(), "alice", id)
			require.NoError(t, err)
			ok, err := lastRuns.RequeueIfUnconfirmed(context.Background(), "alice", id, run.RunnerID, run.LeaseEpoch, bson.D{{Key: "state", Value: model.RunQueued}})
			require.NoError(t, err)
			require.True(t, ok)
		}
		e.choose(t, second)
		code, _ := e.lease(t, tok)
		require.Equal(t, http.StatusNoContent, code)
		require.Equal(t, 1, runsOpened(model.RunFailed), "it ends and says why")
		_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
		require.Contains(t, line, "not started: its conversation is only on ")
		require.Contains(t, line, "your computer is set to "+second.Name)
	}
}

// Resume of a hosted session asks for the same person and page as Take over.
func TestHandoff_ResumeOnlyByASignedInMemberOnOurPage(t *testing.T) {
	opened := openedByHand(t)
	e, base, take := opened.e, opened.base, opened.take
	for name, h := range map[string][2]string{
		"API token":       {"X-Test-Token", "1"},
		"limited sign-in": {"X-Test-Areas", "work"},
		"cross-site":      {"Sec-Fetch-Site", "cross-site"},
		"no origin":       {"Sec-Fetch-Site", ""},
		"plain form post": {"HX-Request", ""},
	} {
		req := pageReq(base+"/"+take.ID+"/resume", nil, "alice")
		req.Header.Set(h[0], h[1])
		code, body := e.do(t, req)
		require.Equal(t, http.StatusForbidden, code, name+": "+body)
	}
	carol := pageReq(base+"/"+take.ID+"/resume", nil, "alice")
	carol.Header.Set("X-Test-Person", "carol")
	_, answer := e.do(t, carol)
	require.Contains(t, answer, "another member's machine")
	require.Zero(t, runsOpened(model.RunQueued))
}
