package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/proto"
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
	require.Contains(t, page, "settings-list-runners from:body", "the list follows the runner's answer")

	require.Contains(t, page, "removal requested just now, waiting for the runner", "the folder's row says it")
	require.NotContains(t, page, "data-part-notice")

	_, page = e.do(t, formReq(http.MethodPost, "/settings/runners/"+hr.RunnerID+"/folders/remove", url.Values{"path": {"/d/runs/HERO-1/app"}}, "bob"))
	require.Contains(t, page, "runner not found", "another owner cannot ask")

	_, body = e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Len(t, hr.Remove, 1)
	require.True(t, hr.Remove[0].Discard)
	_, page = e.do(t, formReq(http.MethodGet, "/settings/runners/panel", nil, "alice"))
	require.Contains(t, page, "folder-asked", "taken, not answered yet")
	hr = proto.HelloResponse{}
	_, body = e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Empty(t, hr.Remove, "handed over once")

	answered := strings.TrimSuffix(helloFolders, "}") + `,"removals":[{"path":"/d/runs/HERO-1/app","removed":false,"reason":"it is in use","at":"2026-12-18T10:00:00Z"}]}`
	e.do(t, jsonReq("/api/runner/v1/hello", answered, tok))
	_, page = e.do(t, formReq(http.MethodGet, "/settings/runners/panel", nil, "alice"))
	require.NotContains(t, page, "folder-asked")
	require.Contains(t, page, "kept: it is in use")
}

// An action on a page that lists the revoked runners keeps them listed.
func TestAction_KeepsTheRevokedListed(t *testing.T) {
	e := newEnv(t)
	_, body := e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, e.pairAs(t, "alice")))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	id := hr.RunnerID
	press := func(from string) string {
		req := formReq(http.MethodPost, "/settings/runners/"+id+"/revoke", nil, "alice")
		req.Header.Set("HX-Current-URL", from)
		_, page := e.do(t, req)
		return page
	}
	require.Contains(t, press("https://app.example.com/settings/runners?revoked=1"), `id="runner-row-`+id)
}

func TestHello_ReportsClosedTasksOfFolders(t *testing.T) {
	e := newEnv(t, func(h *handlers.Handler) {
		h.SetTaskKeys(keyStates(t, map[string]string{"HERO-1": "done", "HERO-2": "in_progress"}))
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
		h.SetTaskKeys(keyStates(t, map[string]string{"HERO-1": "cancelled", "HERO-2": "someday"}))
	})
	tok := e.pairAs(t, "alice")
	_, body := e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Equal(t, map[string]string{"HERO-1": "cancelled"}, hr.Closed)
}

var mergedOne = []proto.MergedBranch{{Repo: "o/r", Branch: "hero/HERO-1", Head: "aa", Commit: "bb"}}

// "merged" alone is never sent: a runner took it as leave to delete a branch
// that had newer commits.
func TestHello_ReportsPRStatesOfFolders(t *testing.T) {
	t1 := bson.NewObjectID()
	states := map[string]string{t1.Hex(): "merged"}
	e := newEnv(t, func(h *handlers.Handler) {
		h.SetTaskKeys(keyIDs(t, map[string]bson.ObjectID{"HERO-1": t1}))
		h.SetTaskPRStates(prStates(t, states))
	})
	tok := e.pairAs(t, "alice")
	hello := func() (hr proto.HelloResponse) {
		_, body := e.do(t, jsonReq("/api/runner/v1/hello", helloFolders, tok))
		require.NoError(t, json.Unmarshal([]byte(body), &hr))
		return hr
	}
	hr := hello()
	require.Empty(t, hr.PRs)
	require.Equal(t, map[string][]proto.MergedBranch{"HERO-1": mergedOne}, hr.Merged)

	states[t1.Hex()] = "closed"
	hr = hello()
	require.Equal(t, map[string]string{"HERO-1": "closed"}, hr.PRs)
	require.Empty(t, hr.Merged)
}

// The first review the hub asks about is over.
func TestHello_SaysWhichReviewsEnded(t *testing.T) {
	over, runs := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
	keys := taskRefs(t, nil)
	keys.EXPECT().EndedReviews(anything, anything).RunAndReturn(func(_ context.Context, ids []bson.ObjectID) ([]bson.ObjectID, error) {
		return ids[:1], nil
	})
	e := newEnv(t, func(h *handlers.Handler) { h.SetTaskKeys(keys) })
	_, body := e.do(t, jsonReq("/api/runner/v1/hello", `{"reviewTrees":["nonsense","`+over+`","`+runs+`"]}`, e.pairAs(t, "alice")))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(body), &hr))
	require.Equal(t, []string{over}, hr.EndedReviews)
}
