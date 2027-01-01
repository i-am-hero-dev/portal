package handlers_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

// The check read hand-over A; the author took the task and handed over B before the old
// check posted its back. B is another round: it stays in review. The verdict is kept.
func TestReview_AnOldCheckDoesNotMoveANewHandOver(t *testing.T) {
	e, tasks := runEnv(t)
	rv := newReviewLog(t)
	lastService.SetReviewer(rv.store)
	tok := e.pairAs(t, "alice")
	tk := tasks.add("HERO-1")
	tk.Status = taskmodel.StatusReview
	tk.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusReview}}
	e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"v","maxRuns":2,"minFreeGB":20,"freeGB":120,"doctor":[],"modes":["test","auto"],"pipelines":["auto@v1","check@v1"]}`, tok))
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)
	before := len(lastStatus.moved)

	// Handed over again, completely, before the old check posts.
	tk.StatusHistory = append(tk.StatusHistory, taskmodel.StatusChange{To: taskmodel.StatusInProgress}, taskmodel.StatusChange{To: taskmodel.StatusReview})
	back := `{"verdict":"back","summary":"a bug","points":[{"severity":"should","where":"a.go:3","what":"bug"}]}`
	code, body = e.do(t, jsonReq(fmt.Sprintf(proto.PathReviewFmt, run.ID), back, tok))
	require.Equal(t, http.StatusNoContent, code, body)
	require.Len(t, rv.got, 1, "the verdict is kept")
	require.Len(t, lastStatus.moved, before, "hand-over B stays in review")
}

// round is a check of a task in review whose history is empty, leased by a runner, and the
// post of a back of it.
func round(t *testing.T) (tk *taskmodel.Task, run proto.Run, back func()) {
	t.Helper()
	e, tasks := runEnv(t)
	rv := newReviewLog(t)
	lastService.SetReviewer(rv.store)
	tok := e.pairAs(t, "alice")
	tk = tasks.add("HERO-1")
	tk.Status = taskmodel.StatusReview
	e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"v","maxRuns":2,"minFreeGB":20,"freeGB":120,"doctor":[],"modes":["test","auto"],"pipelines":["auto@v1","check@v1"]}`, tok))
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run = e.lease(t, tok)
	return tk, run, func() {
		t.Helper()
		code, body := e.do(t, jsonReq(fmt.Sprintf(proto.PathReviewFmt, run.ID), `{"verdict":"back","summary":"a bug","points":[{"severity":"should","where":"a.go:3","what":"bug"}]}`, tok))
		require.Equal(t, http.StatusNoContent, code, body)
		require.Len(t, rv.got, 1, "the verdict is kept")
	}
}

// Hand-over A was the first thing in the life of the task, so its round is 0: that is a
// round like any other, and no missing one.
func TestReview_AnOldCheckOfAnEmptyHistory(t *testing.T) {
	tk, _, back := round(t)
	tk.StatusHistory = []taskmodel.StatusChange{{To: taskmodel.StatusInProgress}, {To: taskmodel.StatusReview}}
	back()
	require.Empty(t, lastStatus.moved, "hand-over B stays in review")

	tk, _, back = round(t)
	back()
	require.Equal(t, []string{tk.ID.Hex() + " todo"}, lastStatus.moved, "nobody moved it since")
}

// A run that was leased by a hub from before the round was kept.
func TestReview_ARunWithoutItsRound(t *testing.T) {
	_, run, back := round(t)
	id, err := bson.ObjectIDFromHex(run.ID)
	require.NoError(t, err)
	require.NoError(t, lastRuns.Set(t.Context(), "alice", id, bson.D{{Key: "taskRound", Value: nil}}))
	back()
	require.Empty(t, lastStatus.moved)
}
