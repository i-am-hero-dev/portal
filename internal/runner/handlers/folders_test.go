package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

const helloFolders = `{"version":"v1","maxRuns":1,"minFreeGB":5,"freeGB":50,"folders":[
 {"path":"/d/runs/HERO-1/app","taskKey":"HERO-1","repo":"o/app","state":"dirty"},
 {"path":"/d/runs/HERO-2/app","taskKey":"HERO-2","repo":"o/app","state":"live"}]}`

func TestRemoveFolder_QueuedOnceForTheRunner_UnknownPathRefused(t *testing.T) {
	e := newEnv(t)
	tok := e.pairAs(t, "alice")
	_, body := e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Empty(t, hr.Remove)

	_, page := e.do(t, formReq(http.MethodGet, "/settings/runners/panel", nil, "alice"))
	require.Contains(t, page, "Discard &amp; remove", "a dirty folder asks to discard")
	require.Contains(t, page, "/d/runs/HERO-2/app")

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/"+hr.RunnerID+"/folders/remove", url.Values{"path": {"/etc"}}, "alice"))
	require.Contains(t, page, "not one the runner reported")

	code, page := e.do(t, formReq(http.MethodPost, "/settings/runners/"+hr.RunnerID+"/folders/remove", url.Values{"path": {"/d/runs/HERO-1/app"}, "discard": {"1"}}, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, page, `hx-get="/settings/runners/panel"`, "polls until the runner answered")

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/"+hr.RunnerID+"/folders/remove", url.Values{"path": {"/d/runs/HERO-1/app"}}, "bob"))
	require.Contains(t, page, "runner not found", "another owner cannot ask")

	_, body = e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Len(t, hr.Remove, 1)
	require.True(t, hr.Remove[0].Discard)
	hr = proto.HelloResponse{}
	_, body = e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Empty(t, hr.Remove, "handed over once")
}

type fakeTaskKeys map[string]string

func (f fakeTaskKeys) GetByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	st, ok := f[key]
	if !ok {
		return nil, errx.NotFound("task not found")
	}
	return &taskmodel.Task{Key: key, Status: st}, nil
}

func TestHello_ReportsClosedTasksOfFolders(t *testing.T) {
	e := newEnv(t, func(h *handlers.Handler) {
		h.SetTaskKeys(fakeTaskKeys{"HERO-1": "done", "HERO-2": "in_progress"})
	})
	tok := e.pairAs(t, "alice")
	_, body := e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Equal(t, map[string]string{"HERO-1": "done"}, hr.Closed, "open and unknown tasks are left out")
}

// A cancelled task is closed too: the runner may clean its folder like a done one's.
func TestHello_ReportsCancelledTasksAsClosed(t *testing.T) {
	e := newEnv(t, func(h *handlers.Handler) {
		h.SetTaskKeys(fakeTaskKeys{"HERO-1": "cancelled", "HERO-2": "someday"})
	})
	tok := e.pairAs(t, "alice")
	_, body := e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Equal(t, map[string]string{"HERO-1": "cancelled"}, hr.Closed)
}

type fakePRStates map[string]string

func (f fakePRStates) PRState(_ context.Context, id bson.ObjectID) (string, error) {
	return f[id.Hex()], nil
}

func TestHello_ReportsPRStatesOfFolders(t *testing.T) {
	t1 := bson.NewObjectID()
	e := newEnv(t, func(h *handlers.Handler) {
		h.SetTaskKeys(fakeTaskKeysIDs{"HERO-1": t1})
		h.SetTaskPRStates(fakePRStates{t1.Hex(): "merged"})
	})
	tok := e.pairAs(t, "alice")
	_, body := e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Equal(t, map[string]string{"HERO-1": "merged"}, hr.PRs)
}

type fakeTaskKeysIDs map[string]bson.ObjectID

func (f fakeTaskKeysIDs) GetByKey(_ context.Context, key string) (*taskmodel.Task, error) {
	id, ok := f[key]
	if !ok {
		return nil, errx.NotFound("task not found")
	}
	return &taskmodel.Task{ID: id, Key: key, Status: "in_progress"}, nil
}
