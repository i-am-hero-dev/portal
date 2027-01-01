package handlers_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

const chooseLink = `href="/settings/runners#runners-h"`

// secondMachine pairs another healthy machine; r stays on the first.
func secondMachine(t *testing.T, e *env, r *model.Run) (first, second *model.Runner) {
	t.Helper()
	e.do(t, jsonReq("/api/runner/v1/hello", helloOK, e.pairAs(t, "alice")))
	rs, err := e.store.FindActive(ctxFor("alice"))
	require.NoError(t, err)
	require.Len(t, rs, 2)
	if rs[0].ID == *r.RunnerID {
		return rs[0], rs[1]
	}
	return rs[1], rs[0]
}

func (e *env) refused(t *testing.T, base string, r *model.Run, why string) {
	t.Helper()
	_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.NotContains(t, line, `id="task-runs-takeover"`)
	require.Contains(t, line, why)
	_, answer := e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	require.Contains(t, answer, "not taken over: ")
	require.Contains(t, answer, why)
	require.False(t, stored(t, r).TakeOverAfter)
}

// Two healthy machines: only the one the person works at opens the session.
func TestHandoff_OnlyOnThePersonsComputer(t *testing.T) {
	e, tok, base, r, report := handoffEnv(t, "ok")
	first, second := secondMachine(t, e, r)

	e.refused(t, base, r, "you have not said yet which computer is yours")
	_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.Contains(t, line, chooseLink)

	code, _ := e.do(t, pageReq("/settings/runners/"+second.ID.Hex()+"/mine", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	e.refused(t, base, r, "and your computer is set to "+second.Name)

	code, panel := e.do(t, pageReq("/settings/runners/"+first.ID.Hex()+"/mine", nil, "alice"))
	require.Equal(t, http.StatusOK, code)
	require.Contains(t, panel, `tabindex="-1" class="t-chip t-s-out"`)
	_, line = e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.Contains(t, line, `id="task-runs-takeover"`)

	// Another member cannot open it at all.
	carol := pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice")
	carol.Header.Set("X-Test-Person", "carol")
	_, answer := e.do(t, carol)
	require.Contains(t, answer, "another member's machine")
	require.False(t, stored(t, r).TakeOverAfter)

	// The choice moved while the turn went on: nothing is opened, and it says why.
	e.do(t, pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice"))
	require.True(t, stored(t, r).TakeOverAfter)
	e.do(t, pageReq("/settings/runners/"+second.ID.Hex()+"/mine", nil, "alice"))
	report("4", model.RunExited, "")
	report("4", model.RunCleaned, "/data/runs/x")
	code, _ = e.lease(t, tok)
	require.Equal(t, http.StatusNoContent, code)
	require.Contains(t, stored(t, r).Reason, "your computer is set to "+second.Name)
}

func TestHandoff_RefusedWhenTheMachineIsAway(t *testing.T) {
	for _, gone := range []bool{false, true} {
		e, _, base, r, report := handoffEnv(t, "ok")
		report("4", model.RunExited, "")
		report("4", model.RunCleaned, "/data/runs/x")
		rs, err := e.store.FindActive(ctxFor("alice"))
		require.NoError(t, err)
		why := "which is offline"
		if gone {
			require.NoError(t, e.store.Revoke(ctxFor("alice"), rs[0].ID, utc.Now()))
			why = "not paired any more"
		} else {
			require.NoError(t, e.store.Touch(context.Background(), rs[0].ID, &rs[0].Status, utc.Now().Add(-24*time.Hour)))
		}
		e.refused(t, base, r, why)
	}
}

// The runner went away in the middle of the turn: the line says so.
func TestHandoff_LiveRunWithItsRunnerOffline(t *testing.T) {
	e, _, base, r, _ := handoffEnv(t, "ok")
	require.NoError(t, lastRuns.Set(context.Background(), "alice", r.ID, bson.D{{Key: "state", Value: model.RunOffline}}))
	_, line := e.do(t, formReq(http.MethodGet, base, nil, "alice"))
	require.NotContains(t, line, `id="task-runs-takeover"`)
	require.Contains(t, line, "Start the runner there")
}

// A machine that never reported a terminal is not taken to have one.
func TestHandoff_RefusedWithoutAReportedTerminal(t *testing.T) {
	e, _, base, r, _ := handoffEnv(t, "ok")
	require.NoError(t, e.store.Touch(context.Background(), *r.RunnerID, &model.Status{Version: "v0.1.0"}, utc.Now()))
	e.refused(t, base, r, "where herdr does not work")
}

// The same checks as an approval on the web.
func TestHandoff_OnlyASignedInMemberOnOurPage(t *testing.T) {
	e, _, base, r, _ := handoffEnv(t, "ok")
	for name, tc := range map[string]struct {
		who, key, value string
		want            int
	}{
		"another tenant":  {"bob", "", "", http.StatusNotFound},
		"API token":       {"alice", "X-Test-Token", "1", http.StatusForbidden},
		"limited sign-in": {"alice", "X-Test-Areas", "work", http.StatusForbidden},
		"cross-site":      {"alice", "Sec-Fetch-Site", "cross-site", http.StatusForbidden},
		"sibling site":    {"alice", "Sec-Fetch-Site", "same-site", http.StatusForbidden},
		"no origin":       {"alice", "Sec-Fetch-Site", "", http.StatusForbidden},
		"plain form post": {"alice", "HX-Request", "", http.StatusForbidden},
	} {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{base + "/" + r.ID.Hex() + "/takeover", "/settings/runners/" + r.RunnerID.Hex() + "/mine"} {
				if tc.who == "bob" && path[1] == 's' {
					continue // the store in memory knows no tenants; see the storage test
				}
				req := pageReq(path, nil, tc.who)
				if tc.key != "" {
					req.Header.Set(tc.key, tc.value)
				}
				code, body := e.do(t, req)
				if tc.want == http.StatusNotFound && code == http.StatusOK {
					require.Contains(t, body, "not found")
					code = tc.want
				}
				require.Equal(t, tc.want, code, body)
			}
			require.False(t, stored(t, r).TakeOverAfter)
		})
	}
	for _, page := range []string{base, "/settings/runners"} {
		get := formReq(http.MethodGet, page, nil, "alice")
		get.Header.Set("X-Test-Areas", "work")
		_, body := e.do(t, get)
		require.NotContains(t, body, `id="task-runs-takeover"`)
		require.NotContains(t, body, "This is my computer</button>", "no button that would only be refused")
	}
	req := pageReq(base+"/"+r.ID.Hex()+"/takeover", nil, "alice")
	req.Header.Del("Sec-Fetch-Site")
	req.Header.Set("Origin", "https://hub.example.com")
	code, body := e.do(t, req)
	require.Equal(t, http.StatusOK, code, body)
	require.True(t, stored(t, r).TakeOverAfter, "an older browser sends only its origin")
}
