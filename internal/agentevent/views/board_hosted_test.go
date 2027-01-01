package views_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/views"
	runnermodel "iamhero.dev/internal/runner/model"
)

// Hosted runs may share a title. The lists show a short id of each and the
// details the full one: of the agent's session, or of the run before it has one.
func TestHosted_RunsOfOneTitleAreToldApartByID(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	with := func(run, session string) *runnermodel.Run {
		return hostedRun(now, func(r *runnermodel.Run) {
			id, err := bson.ObjectIDFromHex(run)
			require.NoError(t, err)
			r.ID, r.SessionID = id, session
		})
	}
	// The last two were made in the same second: their ids start alike.
	v := views.AllSessionsView{Now: now, Project: "DEMO", Runs: []*runnermodel.Run{
		with("6b325e096f0000000000bff1", "1f0c2a34-0000-4000-8000-000000000001"),
		with("6b325e096f0000000000bff2", ""),
		with("6b325e096f0000000000bff3", ""),
	}}
	var b bytes.Buffer
	require.NoError(t, views.Sessions(views.SessionsView{ProjectID: "abc", ProjectKey: "DEMO", Recent: v.LastHour(), Now: now}).Render(context.Background(), &b))
	assert.Contains(t, b.String(), `title="1f0c2a34-0000-4000-8000-000000000001">1f0c2a34</span>`)
	assert.Contains(t, b.String(), `title="6b325e096f0000000000bff2">run …0000bff2</span>`)
	assert.Contains(t, b.String(), `title="6b325e096f0000000000bff3">run …0000bff3</span>`)

	list := render(t, &v)
	for _, short := range []string{">1f0c2a34</span>", ">run …0000bff2</span>", ">run …0000bff3</span>"} {
		assert.Contains(t, list, short, "on the Sessions page too")
	}

	detail := func(r *runnermodel.Run) string {
		var d bytes.Buffer
		require.NoError(t, views.HostedDetail(views.HostedView{Run: r, Now: now}).Render(context.Background(), &d))
		return d.String()
	}
	first, second := detail(v.Runs[0]), detail(v.Runs[1])
	assert.Contains(t, first, "<code>1f0c2a34-0000-4000-8000-000000000001</code>")
	assert.Contains(t, first, "<code>6b325e096f0000000000bff1</code>")
	assert.Contains(t, second, "<code>6b325e096f0000000000bff2</code>")
	assert.NotContains(t, second, "session id")
}

func TestHosted_TheOrchestratorWaits(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	r := hostedRun(now, func(r *runnermodel.Run) {
		r.State, r.Orchestrator = runnermodel.RunRunning, &runnermodel.OrchestratorJob{ProjectKey: "DEMO", Tick: &runnermodel.Tick{ID: r.ID, EndedAt: &now}}
	})
	html := render(t, &views.AllSessionsView{Now: now, Project: "DEMO", Runs: []*runnermodel.Run{r}})
	assert.Contains(t, html, "waits for the next event of the project")
	r.Orchestrator.FinishAt = &now
	assert.Contains(t, render(t, &views.AllSessionsView{Now: now, Project: "DEMO", Runs: []*runnermodel.Run{r}}), "It was asked to end.")
	r.Orchestrator.Tick.EndedAt, r.Orchestrator.FinishAt = nil, nil
	assert.NotContains(t, render(t, &views.AllSessionsView{Now: now, Project: "DEMO", Runs: []*runnermodel.Run{r}}), "waits for the next event")
}

func TestHosted_TheOrchestratorWaitsForAPlace(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	full := now.Add(-time.Minute)
	r := hostedRun(now, func(r *runnermodel.Run) {
		r.State, r.Orchestrator = runnermodel.RunRunning, &runnermodel.OrchestratorJob{ProjectKey: "DEMO", Tick: &runnermodel.Tick{ID: r.ID, At: now.Add(-85 * time.Minute), FullAt: &full}}
	})
	list := func() string {
		return render(t, &views.AllSessionsView{Now: now, Project: "DEMO", Runs: []*runnermodel.Run{r}})
	}
	html := list()
	assert.Contains(t, html, ">waits for a place · 1h 25m</span>", "in words on the line")
	assert.Contains(t, html, "It waits for a free place on studio since 05-04 08:35 UTC")
	assert.NotContains(t, html, "Its agent works.")
	var d bytes.Buffer
	require.NoError(t, views.HostedDetail(views.HostedView{Run: r, Now: now}).Render(context.Background(), &d))
	assert.Contains(t, d.String(), ">waits for a place · 1h 25m</span>")

	v := views.AllSessionsView{Now: now, Project: "DEMO", Runs: []*runnermodel.Run{r}}
	var panel bytes.Buffer
	require.NoError(t, views.Sessions(views.SessionsView{ProjectID: "abc", ProjectKey: "DEMO", Recent: v.LastHour(), Now: now}).Render(context.Background(), &panel))
	assert.Contains(t, panel.String(), ">waits for a place", "in words on the project page too")

	r.Orchestrator.Tick.TakenAt = &now
	assert.Contains(t, list(), "Its agent works.")
	assert.NotContains(t, list(), "waits for a place")
}
