package handlers_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	qamodel "iamhero.dev/internal/epicqa/model"
	qa "iamhero.dev/internal/epicqa/service"
	qasvcmocks "iamhero.dev/internal/epicqa/service/mocks"
	"iamhero.dev/internal/repofile"
	repomocks "iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const (
	qaFirst  = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	qaSecond = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
)

// qaWalk is an epic with one subtask and a scripted walker: it leases the run of a round
// and posts its result as the runner does.
type qaWalk struct {
	*env
	ctx       context.Context
	epic, sub *taskmodel.Task
	landed    []deliverymodel.Commit
	store     *qaBook
	rounds    *qa.Rounds
	tok       string
}

func newQAWalk(t *testing.T) *qaWalk {
	e, tasks := runEnv(t)
	w := &qaWalk{env: e, ctx: ctxFor("alice"), epic: tasks.add("DEMO-1"), sub: tasks.add("DEMO-2"), tok: e.pairAs(t, "alice")}
	w.epic.ProjectID, w.epic.Status, w.sub.Status = bson.NewObjectID(), taskmodel.StatusReview, taskmodel.StatusDone
	w.epic.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: "Scenario: an empty title is refused"}, {ID: "S2", Text: "Scenario: a member reads the list"}}
	w.landed = []deliverymodel.Commit{{Repo: "acme/shop", SHA: qaFirst, OnDefault: true, At: utc.Now()}}
	w.store = newQABook(t, w.epic.ID)
	epics := qaEpics(t, w.epic, []*taskmodel.Task{w.sub}, []*taskmodel.Comment{
		{ID: bson.NewObjectID(), Type: taskmodel.CommentReport, Body: "REPORT-TEXT"}, {ID: bson.NewObjectID(), Type: taskmodel.CommentReview, Body: "REVIEW-TEXT"},
	})
	merged := qaMerged(t, w.epic.ID, func() []deliverymodel.Delivery {
		return []deliverymodel.Delivery{{TaskID: w.sub.ID, Commits: w.landed}}
	})
	lastService.SetQARounds(&qa.Results{Epics: epics, Store: w.store, Merged: merged, Now: utc.Now})
	w.rounds = &qa.Rounds{
		Epics: epics, Store: w.store, Merged: merged, Models: qaModels(t), Profiles: qaProfile(t), Now: utc.Now,
		Walks: &service.QAWalks{Runs: lastRuns, Machines: e.store, Workflows: quietWorkflows(t), Plan: anyNumber(t), Now: utc.Now},
		Repos: func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/shop"}, nil },
	}
	code, body := e.do(t, jsonReq(proto.PathHello, `{"version":"1","modes":["auto"],"pipelines":["epic-qa@v1"]}`, w.tok))
	require.Equal(t, http.StatusOK, code, body)
	return w
}

// qaModels names who worked on the epic's tasks.
func qaModels(t *testing.T) *qasvcmocks.Workers {
	t.Helper()
	m := qasvcmocks.NewWorkers(t)
	m.EXPECT().Worked(anything, anything).Return([]string{"claude-opus-5-6"}, nil).Maybe()
	return m
}

// qaProfile is the repo file that names the roles of the app.
func qaProfile(t *testing.T) *repomocks.GitHub {
	t.Helper()
	m := repomocks.NewGitHub(t)
	m.EXPECT().ReadAt(anything, anything, "acme/shop", anything, anything).
		Return(&repofile.Read{Data: []byte("roles: [{name: owner, login: /demo}, {name: member, login: '/demo?as=member'}]")}, nil).Maybe()
	return m
}

// lease starts a round and gives its run to the runner.
func (w *qaWalk) lease(t *testing.T) (*qamodel.Round, *proto.Run) {
	t.Helper()
	r, err := w.rounds.Start(w.ctx, &qa.Ask{EpicID: w.epic.ID, Person: "alice"})
	require.NoError(t, err)
	require.Equal(t, qamodel.StateWalking, r.State, r.Reason)
	code, run := w.env.lease(t, w.tok)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, r.RunID.Hex(), run.ID)
	return r, &run
}

func (w *qaWalk) post(t *testing.T, r *qamodel.Round, res *qamodel.Result) (int, string) {
	t.Helper()
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	return w.do(t, jsonReq(fmt.Sprintf(proto.PathQAResultFmt, r.RunID.Hex()), string(raw), w.tok))
}

// ended reports the run of the round as over, so that the next one can start.
func (w *qaWalk) ended(t *testing.T, r *qamodel.Round) {
	t.Helper()
	for _, state := range []string{model.RunRunning, model.RunExited, model.RunCleaned} {
		code, _ := w.report(t, w.tok, r.RunID.Hex(), state)
		require.Equal(t, http.StatusOK, code, state)
	}
}

func (w *qaWalk) stored(t *testing.T, r *qamodel.Round) *qamodel.Round {
	t.Helper()
	got, err := w.store.ByRun(w.ctx, r.RunID)
	require.NoError(t, err)
	return got
}

func qaFound(kind, role, item, issue string) qamodel.Finding {
	f := qamodel.Finding{Kind: kind, Role: role, Step: "opened the list", Item: item, Issue: issue, What: "seen: " + issue, Evidence: "HTTP 200", Caught: "unsure"}
	if kind == qamodel.KindGap {
		f.Question, f.Proposal = "Which order?", "By name."
	}
	return f
}

func qaResult(sha string, fs ...qamodel.Finding) *qamodel.Result {
	return &qamodel.Result{Commit: sha, Findings: fs, Walked: []qamodel.Walked{{Role: "owner", Steps: []string{"signed in"}}, {Role: "member", Steps: []string{"signed in"}}}}
}

// Round one finds four kinds as two roles. Round two answers what is open, takes regressions
// only, and cannot close a gap that the owner did not decide. His answer lets round three.
func TestQARounds_FromTheFirstToAPass(t *testing.T) {
	w := newQAWalk(t)
	r, run := w.lease(t)
	assert.Equal(t, "claude-sonnet-5-6", run.QA.Model)
	assert.Contains(t, run.TaskData, "an empty title is refused")
	for _, hidden := range []string{"REPORT-TEXT", "REVIEW-TEXT", "DEMO-2", qaFirst} {
		assert.NotContains(t, run.TaskData, hidden)
	}
	code, body := w.post(t, r, qaResult(qaFirst,
		qaFound(qamodel.KindDefect, "owner", "S1", "empty-title"), qaFound(qamodel.KindGap, "member", "S2", "sort-order"),
		qaFound(qamodel.KindBeyond, "member", "description", "export"), qaFound(qamodel.KindNoise, "owner", "S2", "slow-page")))
	require.Equal(t, http.StatusNoContent, code, body)
	got := w.stored(t, r)
	require.Len(t, got.Findings, 4)
	defect, gap := got.Findings[0].Key, got.Findings[1].Key
	assert.Equal(t, []string{"DEMO-1/defect/S1/empty-title", "DEMO-1/gap/S2/sort-order"}, []string{defect, gap})
	assert.Equal(t, []string{"DEMO-1/beyond/description/export", "DEMO-1/noise/S2/slow-page"}, []string{got.Findings[2].Key, got.Findings[3].Key})
	w.ended(t, r)

	// Another commit, and a scenario with another text: it is context, no new ground.
	w.landed = append(w.landed, deliverymodel.Commit{Repo: "acme/shop", SHA: qaSecond, OnDefault: true, At: utc.Now().Add(time.Minute)})
	w.epic.Scenarios[1].Text += " by page"
	r, run = w.lease(t)
	assert.Contains(t, run.TaskData, "look only for regressions")
	assert.Contains(t, run.TaskData, "The owner has not decided it")
	answered := func(gapState string, fs ...qamodel.Finding) *qamodel.Result {
		res := qaResult(qaSecond, fs...)
		res.Rechecks = []qamodel.Recheck{{Key: defect, State: qamodel.RecheckClosed, Evidence: "HTTP 422"}, {Key: gap, State: gapState, Evidence: "the list"}}
		return res
	}
	code, body = w.post(t, r, answered(qamodel.RecheckClosed))
	require.Equal(t, http.StatusUnprocessableEntity, code)
	assert.Contains(t, body, "the owner has not decided")
	for _, kind := range []string{qamodel.KindGap, qamodel.KindBeyond, qamodel.KindNoise} {
		code, body = w.post(t, r, answered(qamodel.RecheckOpen, qaFound(kind, "owner", "S2", "print")))
		require.Equal(t, http.StatusUnprocessableEntity, code)
		assert.Contains(t, body, "looks for regressions")
	}
	code, body = w.post(t, r, answered(qamodel.RecheckOpen))
	require.Equal(t, http.StatusNoContent, code, body)
	got = w.stored(t, r)
	assert.Equal(t, qamodel.StateFound, got.State)
	require.Len(t, got.StillOpen(), 1, "the defect is closed")
	assert.Equal(t, gap, got.StillOpen()[0].Key)
	w.ended(t, r)

	at := utc.Now()
	w.epic.Questions = []taskmodel.Question{{ID: "Q1", Gap: gap, Text: "Which order?", Answer: "By name.", AnsweredWith: taskmodel.AnswerOwn, AnsweredAt: &at}}
	r, run = w.lease(t)
	assert.Contains(t, run.TaskData, "The owner decided it: Q1.")
	res := qaResult(qaSecond)
	res.Rechecks = []qamodel.Recheck{{Key: gap, State: qamodel.RecheckClosed, Evidence: "sorted by name"}}
	code, body = w.post(t, r, res)
	require.Equal(t, http.StatusNoContent, code, body)
	assert.Equal(t, qamodel.StatePassed, w.stored(t, r).State)
}

func TestQARounds_StaleThroughTheEndpoint(t *testing.T) {
	changes := map[string]func(*qaWalk){
		"a decision": func(w *qaWalk) {
			w.epic.Questions = []taskmodel.Question{{ID: "Q1", Text: "Who edits?", Answer: "Everybody.", AnsweredWith: taskmodel.AnswerOwn}}
		},
		"a reopened subtask": func(w *qaWalk) {
			w.sub.StatusHistory = append(w.sub.StatusHistory, taskmodel.StatusChange{To: taskmodel.StatusTodo})
		},
	}
	results := map[string]*qamodel.Result{"a pass": qaResult(qaFirst), "findings": qaResult(qaFirst, qaFound(qamodel.KindDefect, "owner", "S1", "empty-title"))}
	for change, do := range changes {
		for kind, res := range results {
			for _, notRun := range []string{"", " "} {
				t.Run(change+", "+kind+", notRun="+notRun, func(t *testing.T) {
					w := newQAWalk(t)
					r, _ := w.lease(t)
					do(w)
					sent := *res
					sent.NotRun = notRun
					for range 2 {
						code, body := w.post(t, r, &sent)
						require.Equal(t, http.StatusConflict, code, body)
					}
					got := w.stored(t, r)
					assert.Equal(t, qamodel.StateStale, got.State)
					assert.Empty(t, got.Findings)
				})
			}
		}
	}
}
