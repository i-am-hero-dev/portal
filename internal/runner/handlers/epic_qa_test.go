package handlers_test

import (
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	qamodel "iamhero.dev/internal/epicqa/model"
	qa "iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Only a runner that can walk gets the run, with the brief, the commit and the roles, and
// without a token for iamhero. Its result ends the round, or is refused with the fault.
func TestQARun_LeaseAndResult(t *testing.T) {
	e, tasks := runEnv(t)
	old, able := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	hello := func(tok, pipelines string) {
		code, answer := e.do(t, jsonReq(proto.PathHello, `{"version":"1","modes":["auto"],"pipelines":[`+pipelines+`]}`, tok))
		require.Equal(t, http.StatusOK, code, answer)
	}
	epic := tasks.add("DEMO-1")
	epic.TenantID, epic.Status, epic.Scenarios = "alice", taskmodel.StatusDone, []taskmodel.Scenario{{ID: "S1", Text: "Scenario: an empty title is refused"}}
	ctx := ctxFor("alice")
	store := newQABook(t, epic.ID)
	merged := qaMerged(t, epic.ID, func() []deliverymodel.Delivery { return nil })
	lastService.SetQARounds(&qa.Results{Epics: qaEpics(t, epic, nil, nil), Store: store, Merged: merged, Now: utc.Now})
	walks := &service.QAWalks{Runs: lastRuns, Machines: e.store, Workflows: quietWorkflows(t), Plan: anyNumber(t), Now: utc.Now}

	sha := "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	r := &qamodel.Round{
		ID: bson.NewObjectID(), TenantID: "alice", OwnerID: "alice", EpicID: epic.ID, EpicKey: "DEMO-1", Number: 1, State: qamodel.StateWalking, RunID: bson.NewObjectID(),
		Repo: "acme/shop", SHA: sha, Walker: "claude-sonnet-5-6", Roles: []qamodel.Role{{Name: "owner", Login: "/demo"}}, Contract: qamodel.Freeze(epic, nil, nil), CreatedAt: utc.Now(),
	}
	require.NoError(t, store.Add(ctx, r))
	hello(old, `"auto@v1"`)
	why, err := walks.Walk(ctx, r)
	require.NoError(t, err)
	require.Contains(t, why, "no computer of yours")
	hello(able, `"epic-qa@v1"`)
	var wg sync.WaitGroup // two starts at once: one run
	for range 6 {
		wg.Go(func() {
			over, werr := walks.Walk(ctx, r)
			assert.NoError(t, werr)
			assert.Empty(t, over)
		})
	}
	wg.Wait()
	runs := lastMem.which(func(r *model.Run) bool { return r.TaskID == epic.ID })
	require.Len(t, runs, 1)
	require.True(t, runs[0].ReviewsEpic(), "it is no work on the epic")
	require.True(t, runs[0].IsReview())
	code, _ := e.lease(t, old)
	require.Equal(t, http.StatusNoContent, code)
	code, run := e.lease(t, able)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, r.RunID.Hex(), run.ID)
	require.Equal(t, &model.QAJob{Repo: "acme/shop", SHA: sha, Model: "claude-sonnet-5-6", Roles: []model.QARole{{Name: "owner", Login: "/demo"}}}, run.QA)
	require.Equal(t, r.Brief(), run.TaskData)
	require.Empty(t, run.MCPToken, "the walker has no iamhero tools")

	path := fmt.Sprintf(proto.PathQAResultFmt, run.ID)
	post := func(tok, item string) (int, string) {
		return e.do(t, jsonReq(path, `{"commit":"`+sha+`","walked":[{"role":"owner","steps":["signed in"]}],"findings":[{"kind":"defect","role":"owner","step":"saved an empty title","item":"`+item+`","issue":"empty-title","what":"it is saved","evidence":"HTTP 200","caught":"no"}]}`, tok))
	}
	code, _ = post(old, "S1")
	require.Equal(t, http.StatusNotFound, code, "another runner")
	code, body := post(able, "S9")
	require.Equal(t, http.StatusUnprocessableEntity, code)
	require.Contains(t, body, "no line of the contract")
	for range 2 {
		code, body = post(able, "S1")
		require.Equal(t, http.StatusNoContent, code, body)
	}
	got, err := store.ByRun(ctx, r.RunID)
	require.NoError(t, err)
	require.Equal(t, qamodel.StateFound, got.State)
	require.Equal(t, "DEMO-1/defect/S1/empty-title", got.Findings[0].Key)
	require.Equal(t, taskmodel.StatusDone, epic.Status)
}
