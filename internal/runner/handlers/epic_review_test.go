package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// epicParts are the stores an epic review reads: the subtasks, no comments and
// no merged pull requests.
func epicParts(t *testing.T, parts []*taskmodel.Task) (*taskmocks.Storage, *taskmocks.CommentStorage, *deliverymocks.Storage) {
	tasks, comments, merged := taskmocks.NewStorage(t), taskmocks.NewCommentStorage(t), deliverymocks.NewStorage(t)
	tasks.EXPECT().FindByParentID(anything, anything).Return(parts, nil)
	comments.EXPECT().FindByTaskID(anything, anything).Return(nil, nil).Maybe()
	merged.EXPECT().ByTasks(anything, anything).Return(nil, nil).Maybe()
	return tasks, comments, merged
}

// An epic in review gets exactly one run, on the machine that announces it, with
// a token for its subtasks only that is revoked when the run ends.
func TestEpicReviewRun_LeaseTokenAndEnd(t *testing.T) {
	e, tasks := runEnv(t)
	old, able := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	for tok, body := range map[string]string{
		old:  `{"version":"1","modes":["auto"],"pipelines":["codex-session@v1"]}`,
		able: `{"version":"2","modes":["auto"],"pipelines":["codex-session@v1","codex-review@v1"]}`,
	} {
		code, answer := e.do(t, jsonReq(proto.PathHello, body, tok))
		require.Equal(t, http.StatusOK, code, answer)
	}
	epic, now := tasks.add("DEMO-1"), utc.Now()
	epic.TenantID, epic.Status, epic.StatusHistory = "alice", taskmodel.StatusReview, []taskmodel.StatusChange{{To: taskmodel.StatusReview, ChangedAt: now}}
	epic.Claim = &taskmodel.Claim{ActorID: "somebody", ExpiresAt: now.Add(3600e9)} // does not matter to a review
	parts := []*taskmodel.Task{{ID: bson.NewObjectID(), Key: "DEMO-2", Title: "one", Status: taskmodel.StatusReview}, {ID: bson.NewObjectID(), Key: "DEMO-3", Title: "two", Status: taskmodel.StatusReview}}
	subtasks, comments, merged := epicParts(t, parts)
	s := &service.EpicReviews{
		Runs: lastRuns, Worked: noCodexWork(t), Merged: merged, Machines: e.store, Tasks: subtasks, Comments: comments, Workflows: quietWorkflows(t), Plan: anyNumber(t), Log: zap.NewNop(), Now: utc.Now,
		Repos: func(context.Context, bson.ObjectID) ([]string, error) {
			return []string{"acme/shop", "acme/tools"}, nil
		},
	}
	for range 3 {
		require.NoError(t, s.Start(ctxFor("alice"), epic, "alice"))
	}

	code, _ := e.lease(t, old)
	require.Equal(t, http.StatusNoContent, code, "an older runner cannot review")
	code, run := e.lease(t, able)
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, model.CodexPipeline, run.Pipeline)
	require.Equal(t, []string{"DEMO-2", "DEMO-3"}, run.ReviewTasks)
	require.Equal(t, []string{"acme/shop", "acme/tools"}, run.Repos, "the runner clones every repo of the project")
	require.Contains(t, run.TaskData, "Subtasks to judge:\n- DEMO-2 (review) one\n- DEMO-3 (review) two")
	require.Equal(t, "ihr_run_"+run.ID, run.MCPToken)
	require.Equal(t, run.ReviewTasks, lastTokens.judges)
	code, _ = e.lease(t, able)
	require.Equal(t, http.StatusNoContent, code, "exactly one")

	e.report(t, able, run.ID, model.RunRunning)
	e.report(t, able, run.ID, model.RunExited)
	require.Equal(t, []string{run.ID}, lastTokens.revoked)
	require.NoError(t, s.Start(ctxFor("alice"), epic, "alice"))
	code, _ = e.lease(t, able)
	require.Equal(t, http.StatusNoContent, code, "not again for the same move")
	require.Equal(t, taskmodel.StatusReview, epic.Status)
}
