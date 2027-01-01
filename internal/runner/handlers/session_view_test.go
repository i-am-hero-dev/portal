package handlers_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func TestStoredRunnerSession(t *testing.T) {
	a := newApprovalEnv(t)
	run := a.stored(t)
	path := "/runner-sessions/" + a.run
	get := func(who string, want int) string {
		code, page := a.do(t, formReq(http.MethodGet, path, nil, who))
		require.Equal(t, want, code, page)
		return page
	}
	require.Contains(t, get("alice", 200), "none stored")
	get("", 401)
	get("bob", 404)
	_, panel := a.do(t, formReq(http.MethodGet, "/tasks/"+run.TaskID.Hex()+"/runs", nil, "alice"))
	require.Contains(t, panel, `href="`+path+`"`)

	rows := textRows(t, 1, int64(service.SessionWindow)-1)
	a.history = &model.SessionPage{Cursor: 50, Start: 1, Rows: append(rows, model.SessionEvent{
		Kind: string(agent.EventTurnEnd), Seq: 50, Payload: `{"kind":"turn_end","seq":50,"turn":{"text":"finished the review","costUSD":0.1234}}`,
	})}
	a.set(t, bson.E{Key: "hosted", Value: model.HostedState{CostUSD: 0.1234}}, bson.E{Key: "state", Value: model.RunPreparing}, bson.E{Key: "keeperSession", Value: false})
	seen := func(silent time.Duration) {
		at := utc.Now().Add(-silent)
		a.machine = &model.Runner{ID: a.machineID, TenantID: "alice", LastSeenAt: &at}
		a.set(t, bson.E{Key: "lastBeatAt", Value: at})
	}
	check := func(silent time.Duration, offline bool) {
		seen(silent)
		page := ""
		dockertool.WithinBudget(t, 80*time.Millisecond, func() { page = get("alice", 200) })
		require.Equal(t, service.SessionWindow, strings.Count(page, `data-seq="`))
		require.Contains(t, page, "finished the review")
		require.Less(t, strings.Index(page, "finished the review"), strings.Index(page, "message-049"))
		require.Contains(t, page, "$0.1234")
		require.Contains(t, page, `href="/t/DEMO-7"`)
		require.Contains(t, page, model.RunPreparing)
		require.Equal(t, offline, strings.Contains(page, "runner offline"))
	}
	check(0, false)
	check(2*model.OnlineWindow, true)

	fragment := a.update(t, "")
	require.NotContains(t, fragment, "<html")
	require.NotContains(t, fragment, "runner-session-task")
	require.Contains(t, fragment, `hx-swap-oob="outerHTML"`)
	require.NotContains(t, fragment, "every 30s")
	require.Contains(t, fragment, "poll-offline-30s from:body")
	require.Contains(t, fragment, "run-changed-"+run.TaskID.Hex()+" from:body")
	require.Contains(t, fragment, "fresh-refresh")
	require.Contains(t, fragment, "last seen")
	require.Contains(t, fragment, "last known: preparing")
	require.Contains(t, fragment, "finished the review")
	require.Contains(t, fragment, "$0.1234</strong>", "the total of all turns, not only of the visible 50 events")

	a.set(t, bson.E{Key: "state", Value: model.RunOffline}, bson.E{Key: "keeperSession", Value: true})
	page := get("alice", 200)
	require.Contains(t, page, "runner offline")
	require.Contains(t, page, "finished the review")
	require.Contains(t, page, "keeper")
	delete(a.tasks.by, "alice/"+run.TaskID.Hex())
	get("alice", 404)
}
