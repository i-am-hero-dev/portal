//go:build integration

package handlers_test

import (
	"html"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

// helloWithLogins reports a machine with the logins personal (the default)
// and work.
const helloWithLogins = helloHead + `,"profiles":[{"name":"personal","exists":true,"default":true,"login":"in","email":"a***@example.com","plan":"pro"},{"name":"work","exists":true,"login":"in","email":"b***@corp.example","plan":"team"}]}`

// A hands-on start without a pick carries no login (the runner uses its
// default); one with a pick carries it for that run only.
func TestHandsOn_TheLoginPickedForOneStartReachesTheRunner(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	code, resp := e.do(t, jsonReq("/api/runner/v1/hello", helloWithLogins, tok))
	require.Equal(t, http.StatusOK, code, resp)
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	machine := rs[0].ID.Hex()
	tk := tasks.add("HERO-1")
	// The picker's value is "<machine>:<login>": it pins the machine itself.
	start := func(profile string) string {
		v := url.Values{}
		if profile != "" {
			v.Set("profile", machine+":"+profile)
		}
		_, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/hands-on", v, "alice"))
		return body
	}

	require.NotContains(t, start(""), "not started")
	_, run := e.lease(t, tok)
	require.Empty(t, run.Profile, "no pick: the runner's default")
	e.report(t, tok, run.ID, model.RunExited)
	e.report(t, tok, run.ID, model.RunCleaned)

	require.NotContains(t, start("work"), "not started")
	_, run = e.lease(t, tok)
	require.Equal(t, "work", run.Profile)
	e.report(t, tok, run.ID, model.RunExited)
	e.report(t, tok, run.ID, model.RunCleaned)

	_, body := e.do(t, formReq(http.MethodGet, "/tasks/"+tk.ID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, body, "login work · b***@corp.example · team", "the run row shows its login with the masked account")
	require.Contains(t, body, `name="profile"`, "the start screen has the picker")
	require.Contains(t, body, "personal · a***@example.com · pro")

	require.NotContains(t, start(""), "not started", "the next start is on the default again")
	_, run = e.lease(t, tok)
	require.Empty(t, run.Profile)
}

// A login the machine does not have, or whose folder is gone, refuses the
// start with the reason, and nothing is queued.
func TestHandsOn_AGoneOrUnknownLoginRefusesTheStart(t *testing.T) {
	e, tasks := runEnv(t)
	tok := e.pairAs(t, "alice")
	gone := helloHead + `,"profiles":[{"name":"personal","exists":false,"default":true},{"name":"work","exists":false}]}`
	code, resp := e.do(t, jsonReq("/api/runner/v1/hello", gone, tok))
	require.Equal(t, http.StatusOK, code, resp)
	rs, err := e.store.FindByTenant(ctxFor("alice"))
	require.NoError(t, err)
	machine := rs[0].ID.Hex()
	tk := tasks.add("HERO-1")
	post := func(v url.Values) string {
		v.Set("runner", machine)
		if p := v.Get("profile"); p != "" {
			v.Set("profile", machine+":"+p)
		}
		_, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/hands-on", v, "alice"))
		return html.UnescapeString(body)
	}

	require.Contains(t, post(url.Values{}), `the folder of the default Claude profile "personal" is gone`)
	require.Contains(t, post(url.Values{"profile": {"work"}}), `the folder of the Claude profile "work" is gone`)
	require.Contains(t, post(url.Values{"profile": {"nope"}}), `has no Claude profile named "nope"`)
	raw := func(v url.Values) string {
		_, body := e.do(t, formReq(http.MethodPost, "/tasks/"+tk.ID.Hex()+"/runs/hands-on", v, "alice"))
		return html.UnescapeString(body)
	}
	require.Contains(t, raw(url.Values{"profile": {"work"}}), "not one of the picker's", "a login without its machine")
	require.Contains(t, raw(url.Values{"runner": {"6b249ccf630c7f3d4caa7dca"}, "profile": {machine + ":work"}}), "belongs to another machine", "the machine chosen is not the login's")
	require.Contains(t, raw(url.Values{"profile": {machine + ":../x"}}), "has no Claude profile named", "a name the machine did not report is refused")
	code, _ = e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code, "nothing was queued")
}
