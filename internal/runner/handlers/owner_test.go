package handlers_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// member sends a browser request of person, who works in the tenant "team".
func (e *env) member(t *testing.T, person, method, path string, v url.Values) (status int, body string) {
	t.Helper()
	r := formReq(method, path, v, "team")
	r.Header.Set("X-Test-Person", person)
	r.Header.Set("HX-Request", "true")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	return e.do(t, r)
}

// pairMember pairs a machine of person in "team" and says hello from it.
func (e *env) pairMember(t *testing.T, person, name string) string {
	t.Helper()
	code, body := e.do(t, jsonReq(proto.PathPair, `{"name":"`+name+`","host":"`+name+`.local"}`, ""))
	require.Equal(t, http.StatusCreated, code, body)
	pair := between(t, body, `"code":"`, `"`)
	secret := between(t, body, `"secret":"`, `"`)
	code, body = e.member(t, person, http.MethodPost, "/settings/runners/decide", url.Values{"code": {pair}, "approve": {"true"}})
	require.Equal(t, http.StatusOK, code, body)
	code, got := e.poll(t, secret)
	require.Equal(t, http.StatusOK, code)
	code, body = e.do(t, jsonReq(proto.PathHello, helloOK, got.Token))
	require.Equal(t, http.StatusOK, code, body)
	return got.Token
}

// Two members of one workspace, each with a computer: every page and button
// that hangs off a machine is its owner's, the state of a run is everybody's.
func TestSharedTenant_AMachineIsItsOwners(t *testing.T) {
	e, tasks := runEnv(t)
	alice, bob := e.pairMember(t, "alice", "alice-mac"), e.pairMember(t, "bob", "bob-mac")
	machine := func(person string) string {
		_, page := e.member(t, person, http.MethodGet, "/settings/runners", nil)
		return page
	}
	require.Contains(t, machine("alice"), "alice-mac")
	require.NotContains(t, machine("alice"), "bob-mac")
	require.Contains(t, machine("bob"), "bob-mac")
	require.NotContains(t, machine("bob"), "alice-mac")

	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-7", TenantID: "team", Tags: []taskmodel.TagPair{{Key: "agent"}}}
	tasks.by["team/"+task.ID.Hex()] = task
	base := "/tasks/" + task.ID.Hex() + "/runs"

	// Alice's start waits for her machine, also when bob's asks first.
	code, body := e.member(t, "alice", http.MethodPost, base+"/test", nil)
	require.Equal(t, http.StatusOK, code, body)
	code, _ = e.lease(t, bob)
	require.Equal(t, http.StatusNoContent, code)
	code, run := e.lease(t, alice)
	require.Equal(t, http.StatusOK, code)
	id, err := bson.ObjectIDFromHex(run.ID)
	require.NoError(t, err)
	r, err := lastRuns.Get(t.Context(), "team", id)
	require.NoError(t, err)
	require.Equal(t, "alice", r.OwnerID)
	require.NoError(t, lastRuns.Set(t.Context(), "team", id, bson.D{{Key: "sessionID", Value: "session-of-alice"}, {Key: "folder", Value: "/home/alice/run"}, {Key: "state", Value: model.RunRunning}}))

	_, mine := e.member(t, "alice", http.MethodGet, base, nil)
	for _, want := range []string{"alice-mac", "session-of-alice", "/home/alice/run", `id="task-runs-stop"`} {
		require.Contains(t, mine, want)
	}
	_, theirs := e.member(t, "bob", http.MethodGet, base, nil)
	require.Contains(t, theirs, "running")
	require.Contains(t, theirs, "on another member's machine")
	for _, no := range []string{"alice", `id="task-runs-stop"`, "takeover", "resume"} {
		require.NotContains(t, theirs, no)
	}

	for _, path := range []string{"/folders/remove", "/default-login", "/mine", "/revoke"} {
		_, body = e.member(t, "bob", http.MethodPost, "/settings/runners/"+r.RunnerID.Hex()+path, url.Values{"path": {"/home/alice/run"}, "profile": {"default"}})
		require.NotContains(t, body, "alice-mac", path)
	}
	hers, err := e.store.FindActive(ctxAs("team", "alice"))
	require.NoError(t, err)
	require.Len(t, hers, 1, "not revoked")
	require.Empty(t, hers[0].Remove)
	require.Empty(t, hers[0].SetDefault)
	require.Empty(t, hers[0].Seats)
	for _, path := range []string{"/stop", "/resume", "/takeover"} {
		code, body = e.member(t, "bob", http.MethodPost, base+"/"+run.ID+path, nil)
		require.NotContains(t, body, "alice", path)
		require.NotEqual(t, http.StatusOK, code, path+": "+body)
	}
	// Bob cannot send his own start to her machine.
	_, body = e.member(t, "bob", http.MethodPost, base+"/test", url.Values{"runner": {r.RunnerID.Hex()}})
	require.Contains(t, body, "not one of your paired runners")
	r, err = lastRuns.Get(t.Context(), "team", id)
	require.NoError(t, err)
	require.False(t, r.CancelRequested)

	code, body = e.member(t, "alice", http.MethodPost, base+"/"+run.ID+"/stop", nil)
	require.Equal(t, http.StatusOK, code, body)
}

// ctxAs is the context of a request of person, who works in tenantID.
func ctxAs(tenantID, person string) context.Context {
	return actor.WithPerson(ctxFor(tenantID), person)
}
