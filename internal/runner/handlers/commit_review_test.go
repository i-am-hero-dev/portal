package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	reactionmocks "iamhero.dev/internal/reaction/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	servicemocks "iamhero.dev/internal/runner/service/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// A closed task still gets its commit reviewed. Only the machine that announces
// it takes the run, with the commit and a token for this one review.
func TestCommitReviewRun_LeaseAndToken(t *testing.T) {
	e, tasks := runEnv(t)
	old, able := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	for tok, body := range map[string]string{
		old:  `{"version":"1","modes":["auto"],"pipelines":["codex-session@v1","codex-review@v1"]}`,
		able: `{"version":"2","modes":["auto"],"pipelines":["codex-session@v1","codex-review@v1","codex-commit@v1","codex-brief@v1"]}`,
	} {
		code, answer := e.do(t, jsonReq(proto.PathHello, body, tok))
		require.Equal(t, http.StatusOK, code, answer)
	}
	task := tasks.add("DEMO-1")
	task.TenantID, task.Status = "alice", taskmodel.StatusDone
	asked := reactionmocks.NewByTask(t) // no review of the task was asked for automatically
	asked.EXPECT().ByTask(anything, anything).Return(nil, nil).Maybe()
	s := &service.CommitReviews{
		Runs: lastRuns, Worked: noCodexWork(t), Machines: e.store, Comments: sentBack(t, task.ID), Asked: asked, Workflows: quietWorkflows(t), Plan: anyNumber(t), Log: zap.NewNop(), Now: utc.Now,
		Repos: func(context.Context, bson.ObjectID) ([]string, error) {
			return []string{"acme/shop", "acme/tools"}, nil
		},
	}
	in := &runner.CommitReviewStart{RunID: bson.NewObjectID(), ReviewID: bson.NewObjectID(), Task: task, SHA: "1a2b3c4d", Brief: "measure S3"}
	for range 2 {
		require.NoError(t, s.Start(ctxFor("alice"), in))
	}
	// Its runner was rolled back while the run waited.
	hello := func(pipelines string) {
		c, answer := e.do(t, jsonReq(proto.PathHello, `{"version":"1","modes":["auto"],"pipelines":[`+pipelines+`]}`, able))
		require.Equal(t, http.StatusOK, c, answer)
	}
	hello(`"codex-session@v1","codex-review@v1"`)
	code, _ := e.lease(t, able)
	require.Equal(t, http.StatusNoContent, code)
	hello(`"codex-session@v1","codex-review@v1","codex-commit@v1"`)
	code, _ = e.lease(t, able)
	require.Equal(t, http.StatusNoContent, code, "it would leave out the brief")
	hello(`"codex-session@v1","codex-review@v1","codex-commit@v1","codex-brief@v1"`)
	code, _ = e.lease(t, old)
	require.Equal(t, http.StatusNoContent, code)
	code, run := e.lease(t, able)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, in.RunID.Hex(), run.ID)
	require.Equal(t, "1a2b3c4d", run.ReviewCommit)
	require.Equal(t, "measure S3", run.ReviewBrief)
	require.Equal(t, &model.EarlierBack{SHA: "ffffffff", Points: []string{"[should] no test"}}, run.ReviewEarlier)
	require.Len(t, run.ReviewAgreed, 1)
	require.Len(t, run.ReviewAgreed[0].Comments, 2)
	for i, c := range run.ReviewAgreed[0].Comments {
		require.Equal(t, decided[i].ID.Hex(), c.ID)
		require.Equal(t, decided[i].AuthorName, c.By)
		require.Equal(t, decided[i].Body, c.Text)
	}
	require.Equal(t, []string{"DEMO-1"}, run.ReviewTasks)
	require.Equal(t, []string{"acme/shop", "acme/tools"}, run.Repos)
	require.Equal(t, []string{"DEMO-1"}, lastTokens.judges)
	require.Equal(t, in.ReviewID.Hex(), lastTokens.answers)
	code, _ = e.lease(t, able)
	require.Equal(t, http.StatusNoContent, code, "exactly one")
	code, answer := e.do(t, jsonReq(fmt.Sprintf(proto.PathReportFmt, run.ID), `{"state":"preparing","reviewFiles":["a.go"]}`, able))
	require.Equal(t, http.StatusOK, code, answer)
	files, err := s.ChangedFiles(ctxFor("alice"), in.RunID)
	require.NoError(t, err)
	require.Equal(t, []string{"a.go"}, files)
	asksForPast(t, e, old, able, task, run.ID)
	e.report(t, able, run.ID, model.RunRunning)
	e.report(t, able, run.ID, model.RunExited)
	require.Equal(t, []string{run.ID}, lastTokens.revoked)
	require.Equal(t, taskmodel.StatusDone, task.Status)
}

// decided is what two models agreed on about that task.
var decided = [2]taskmodel.Comment{
	{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: "tok#s1", AuthorName: "bob", Body: "Races go to DEMO-31."},
	{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: "tok#codex-1", AuthorName: "carol", Body: "Agree"},
}

// sentBack: a Codex session sent this task back once, and two models settled decided.
func sentBack(t *testing.T, id bson.ObjectID) *taskmocks.CommentStorage {
	comments := taskmocks.NewCommentStorage(t)
	comments.EXPECT().FindByTaskID(anything, anything).RunAndReturn(func(_ context.Context, asked bson.ObjectID) ([]*taskmodel.Comment, error) {
		if asked != id {
			return nil, nil
		}
		first, agreed := decided[0], decided[1]
		return []*taskmodel.Comment{&first, &agreed, {AuthorID: "tok#codex-run-1", Review: &taskmodel.Review{
			Verdict: taskmodel.ReviewBack, SHA: "ffffffff", Points: []taskmodel.ReviewPoint{{Likelihood: "now", Severity: "should", What: "no test"}},
		}}}, nil
	})
	return comments
}

// asksForPast: only the runner of the review gets the findings of earlier ones, also when
// the task gets just their number. The run keeps what the report of the start says, and only
// from the lease that is in force.
func asksForPast(t *testing.T, e *env, other, able string, tk *taskmodel.Task, run string) {
	t.Helper()
	past := servicemocks.NewPastFinder(t) // one finding of an earlier review, whatever the files
	past.EXPECT().FindPastPoints(anything, anything).
		Return([]task.PastPoint{{TaskKey: "DEMO-9", Point: taskmodel.ReviewPoint{Severity: "nit", What: "a typo"}}}, nil)
	lastService.SetPastPoints(past)
	path := fmt.Sprintf(proto.PathPastPointsFmt, run)
	const asked = `{"repo":"acme/shop","files":["a.go"]}`
	code, _ := e.do(t, jsonReq(path, asked, other))
	require.Equal(t, http.StatusNotFound, code)
	code, body := e.do(t, jsonReq(path, asked, able))
	require.Equal(t, http.StatusOK, code, body)
	require.Contains(t, body, `"found":1`)
	require.Equal(t, model.GetsPast(tk.ID), strings.Contains(body, "DEMO-9 (0001-01-01): [nit] a typo"), body)

	id, err := bson.ObjectIDFromHex(run)
	require.NoError(t, err)
	kept := func() *model.PastPoints {
		r, rerr := lastRuns.Get(ctxFor("alice"), "alice", id)
		require.NoError(t, rerr)
		return r.CommitReview.Past
	}
	require.Nil(t, kept(), "the question alone says nothing about the prompt")
	says := func(token, past string) int {
		c, _ := e.do(t, jsonReq(fmt.Sprintf(proto.PathReportFmt, run), `{"state":"running","past":`+past+`}`, token))
		return c
	}
	require.Equal(t, http.StatusOK, says(able, `{"found":3,"given":3}`))
	require.Equal(t, &model.PastPoints{Found: 3, Given: 3}, kept())
	require.Equal(t, http.StatusOK, says(able, `null`), "a heartbeat")
	require.Equal(t, &model.PastPoints{Found: 3, Given: 3}, kept())
	require.Equal(t, http.StatusNotFound, says(other, `{"found":1,"given":0}`))
	require.NotEqual(t, http.StatusOK, says(able, `{"found":1,"given":2}`))
	require.Equal(t, http.StatusOK, says(able, `{"found":0,"given":0,"failed":true}`), "the next start got no answer")
	require.Equal(t, &model.PastPoints{Failed: true}, kept())

	_, err = lastRuns.SetIfLive(ctxFor("alice"), "alice", id, bson.D{{Key: "leaseEpoch", Value: int64(9)}})
	require.NoError(t, err)
	require.Equal(t, http.StatusConflict, says(able, `{"found":2,"given":2}`), "of an old lease")
	require.Equal(t, &model.PastPoints{Failed: true}, kept())
	_, err = lastRuns.SetIfLive(ctxFor("alice"), "alice", id, bson.D{{Key: "leaseEpoch", Value: nil}})
	require.NoError(t, err)
}
