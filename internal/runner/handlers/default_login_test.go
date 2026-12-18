package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

const helloTwoLogins = helloHead + `,"profiles":[{"name":"personal","exists":true,"default":true},{"name":"work","exists":true},{"name":"gone","exists":false}]}`

// The owner's "Make default" reaches the runner once, with its next hello;
// a profile the runner did not report, or whose folder is gone, is refused;
// another owner cannot ask.
func TestDefaultLogin_RequestIsHandedToTheRunnerOnce(t *testing.T) {
	e := newEnv(t)
	tok := e.pairAs(t, "alice")
	code, resp := e.do(t, jsonReq("/api/runner/v1/hello", helloTwoLogins, tok))
	require.Equal(t, http.StatusOK, code, resp)
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	post := func(user, profile string) string {
		_, body := e.do(t, formReq(http.MethodPost, "/settings/runners/"+rs[0].ID.Hex()+"/default-login", url.Values{"profile": {profile}}, user))
		return body
	}

	assert.Contains(t, post("alice", "nope"), "Default login not changed: that is not a Claude profile this runner reported")
	assert.Contains(t, post("alice", "gone"), "not a Claude profile this runner reported")
	assert.Contains(t, post("bob", "work"), "Default login not changed")
	_, got := e.do(t, jsonReq("/api/runner/v1/hello", helloTwoLogins, tok))
	var hr proto.HelloResponse
	require.NoError(t, json.Unmarshal([]byte(got), &hr))
	assert.Empty(t, hr.SetDefault, "nothing was asked yet")

	assert.Contains(t, post("alice", "work"), "default login change to work requested", "the runner row says it waits")
	hello := func(body string) proto.HelloResponse {
		_, got := e.do(t, jsonReq("/api/runner/v1/hello", body, tok))
		var out proto.HelloResponse
		require.NoError(t, json.Unmarshal([]byte(got), &out))
		return out
	}
	// Handed over on every hello until the runner answers: a hello that got
	// lost, or a runner that crashed before answering, loses nothing.
	assert.Equal(t, "work", hello(helloTwoLogins).SetDefault)
	assert.Equal(t, "work", hello(helloTwoLogins).SetDefault, "not consumed by being handed over")

	// An answer for another profile is ignored; the request stays.
	other := helloTwoLogins[:len(helloTwoLogins)-1] + `,"defaultChange":{"profile":"personal","applied":true}}`
	assert.Equal(t, "work", hello(other).SetDefault)

	// A refusal is kept with its reason, shown in the row, and ends the request.
	refused := helloTwoLogins[:len(helloTwoLogins)-1] + `,"defaultChange":{"profile":"work","applied":false,"reason":"folder gone\non this machine"}}`
	assert.Empty(t, hello(refused).SetDefault)
	_, page := e.do(t, formReq(http.MethodGet, "/settings/runners/panel", nil, "alice"))
	assert.Contains(t, page, "default login not changed to work: the runner refused it (folder gone on this machine)")
	assert.NotContains(t, page, "default login change to work requested")
	assert.Empty(t, hello(helloTwoLogins).SetDefault, "answered once, not asked again")

	// An applied answer, a new request clears the old result.
	assert.Contains(t, post("alice", "work"), "default login change to work requested")
	applied := helloTwoLogins[:len(helloTwoLogins)-1] + `,"defaultChange":{"profile":"work","applied":true}}`
	assert.Empty(t, hello(applied).SetDefault)
	_, page = e.do(t, formReq(http.MethodGet, "/settings/runners/panel", nil, "alice"))
	assert.Contains(t, page, "default login changed to work")
}
