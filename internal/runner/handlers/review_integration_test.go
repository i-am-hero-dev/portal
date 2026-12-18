//go:build integration

package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
)

type fakeReviewer struct {
	mu  sync.Mutex
	got []*taskmodel.Review
}

func (f *fakeReviewer) CreateReview(_ context.Context, _ string, r *taskmodel.Review) (*taskmodel.Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, r)
	return &taskmodel.Comment{}, nil
}

func TestCheckRun_ReviewBackMovesTheTaskToTodo(t *testing.T) {
	e, tasks := runEnv(t)
	rv := &fakeReviewer{}
	lastService.SetReviewer(rv)
	tokA, tokB := e.pairAs(t, "alice"), e.pairAs(t, "bob")
	tk := tasks.add("HERO-1")
	tk.Status = taskmodel.StatusReview
	// A task in review runs the check without a tag; the runner has it.
	e.do(t, jsonReq("/api/runner/v1/hello", `{"version":"v","maxRuns":2,"minFreeGB":20,"freeGB":120,"doctor":[],"modes":["test","auto"],"pipelines":["auto@v1","check@v1"]}`, tokA))

	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tokA)
	require.Equal(t, "check@v1", run.Pipeline, "a task in review gets the check")
	path := fmt.Sprintf(proto.PathReviewFmt, run.ID)
	back := `{"verdict":"back","summary":"a bug","points":[{"severity":"should","where":"a.go:3","what":"bug"}]}`

	code, _ = e.do(t, jsonReq(path, back, tokB))
	require.Equal(t, http.StatusNotFound, code, "another runner cannot review it")

	code, body = e.do(t, jsonReq(path, back, tokA))
	require.Equal(t, http.StatusNoContent, code, body)
	require.Len(t, rv.got, 1)
	require.Equal(t, "a.go:3", rv.got[0].Points[0].Where)
	require.Equal(t, []string{tk.ID.Hex() + " todo"}, lastStatus.moved)

	code, _ = e.do(t, jsonReq(path, `{"verdict":"ok","summary":"fine"}`, tokA))
	require.Equal(t, http.StatusNoContent, code)
	require.Len(t, lastStatus.moved, 1, "ok leaves the status alone")
}
