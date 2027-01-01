package views_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	runnermodel "iamhero.dev/internal/runner/model"
)

func panelHTML(t *testing.T, v *views.AllSessionsView, earlier ...model.ProjectSession) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, views.Sessions(views.SessionsView{ProjectID: "PROJECT", ProjectKey: v.Project, Recent: v.LastHour(), Now: v.Now, Sessions: earlier}).Render(context.Background(), &b))
	return b.String()
}

// busyHour is ten open sessions and twenty hosted runs, twelve of them of the orchestrator.
func busyHour(now time.Time) *views.AllSessionsView {
	v := &views.AllSessionsView{Now: now, Project: "DEMO"}
	for i := range 10 {
		v.Rows = append(v.Rows, activeRow(fmt.Sprintf("session-%d", i), now.Add(-time.Duration(i)*time.Minute), func(r *views.AllSessionRow) {
			r.Name, r.TaskKey = fmt.Sprintf("Session %d with a long name that says what it works on today", i), fmt.Sprintf("DEMO-%d", 100+i)
			r.CreatedAt = now.Add(-time.Duration(10-i) * time.Hour)
		}))
	}
	for i := range 20 {
		v.Runs = append(v.Runs, hostedRun(now, func(r *runnermodel.Run) {
			r.ID = bson.ObjectID{11: byte(i + 1)}
			r.CreatedAt, r.Title, r.TaskKey = now.Add(-time.Duration(i)*time.Minute), "Review of the import that stops on a file with an empty last line", "DEMO-7"
			r.Hosted.CostUSD, r.Hosted.CostWhole, r.SessionHigh = 0.25, true, 1
			if i < 12 {
				r.Orchestrator, r.TaskKey = &runnermodel.OrchestratorJob{ProjectKey: "DEMO"}, ""
			}
		}))
	}
	return v
}

func TestSessions_HostedRunsAreOneFold(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	v := busyHour(now)
	open, runs, ok := strings.Cut(panelHTML(t, v), `<details id="asess-runs"`)
	require.True(t, ok)
	assert.Equal(t, 10, strings.Count(open, `class="t-asess"`))
	assert.Contains(t, open, "30 <span", "the count is of all")
	assert.Contains(t, runs, `<h3>hosted runs</h3><span class="tabular-nums whitespace-nowrap">20</span>`)
	assert.Contains(t, runs, "· $5.00</span>")
	assert.Equal(t, 9, strings.Count(runs, `class="t-asess"`), "eight runs and one line for the orchestrator")
	assert.Contains(t, runs, "Orchestrator · 12 runs</a>")

	// A price that is not known makes the sum a lower bound.
	v.Runs[15].Hosted.CostWhole = false
	assert.Contains(t, panelHTML(t, v), "· at least $5.00</span>")

	// A sum of nothing is a price too, and not the same as no price.
	for i := range v.Runs {
		v.Runs[i].Hosted.CostUSD, v.Runs[i].Hosted.CostWhole = 0, true
	}
	assert.Contains(t, panelHTML(t, v), "· $0</span>")
	for i := range v.Runs {
		v.Runs[i].Hosted.CostWhole = false
	}
	assert.Contains(t, panelHTML(t, v), "· price not known</span>")

	// A run that needs the owner is not folded away.
	v.Runs[15].State = runnermodel.RunOffline
	open, runs, _ = strings.Cut(panelHTML(t, v), `<details id="asess-runs"`)
	assert.Less(t, strings.Index(open, "Review of the import"), strings.Index(open, "Session 9"), "it comes first")
	assert.Contains(t, runs, ">19</span>")
}

// Rows that trade places at every refresh cannot be read: the order is by start.
func TestLastHour_TheOrderStaysWhileTheyWork(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	v := busyHour(now)
	ids := func() (out []string) {
		for _, l := range v.LastHour() {
			out = append(out, l.ID)
		}
		return out
	}
	before := ids()
	v.Now = now.Add(time.Minute)
	v.Rows[0].LastEventAt, v.Rows[7].LastEventAt = now.Add(-9*time.Minute), v.Now
	assert.Equal(t, before, ids())
}

func TestSessions_AnEndedOneIsEarlier(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	v := &views.AllSessionsView{Now: now, Project: "DEMO", Rows: []views.AllSessionRow{
		activeRow("works", now, func(*views.AllSessionRow) {}),
		activeRow("over", now, func(r *views.AllSessionRow) { r.Estimate = model.EstimateOffline }),
	}}
	for name, routed := range map[string][]model.ProjectSession{"routed here": {{SessionID: "over"}, {SessionID: "works"}}, "only its task is here": nil} {
		recent, earlier, ok := strings.Cut(panelHTML(t, v, routed...), `id="asess-earlier"`)
		require.True(t, ok, name)
		assert.NotContains(t, recent, `id="asess-over"`, name)
		assert.Equal(t, 1, strings.Count(earlier, `<li id="asess-`), name)
		assert.Contains(t, earlier, `<li id="asess-over"`, name)
		assert.NotContains(t, earlier, `title="over">`, name+": without a name its id is said once")
	}

	// One that has a name shows its id beside it, and says what the project knows
	// of it, whether it ended now or days ago.
	const over, old = "0a1b2c3d-over", "4e5f6a7b-old"
	v.Rows[1] = activeRow(over, now, func(r *views.AllSessionRow) {
		r.Estimate, r.Name, r.TaskKey = model.EstimateOffline, "Import fix", ""
	})
	ofProject := func(id string, last time.Time) model.ProjectSession {
		return model.ProjectSession{SessionID: id, Machine: "laptop", Branch: "import-fix", First: last.Add(-2 * time.Hour), Last: last, Events: 41, TaskKey: "DEMO-7"}
	}
	var b bytes.Buffer
	require.NoError(t, views.Sessions(views.SessionsView{
		ProjectID: "PROJECT", ProjectKey: v.Project, Recent: v.LastHour(), Now: now,
		Sessions: []model.ProjectSession{ofProject(over, now), ofProject(old, now.Add(-48*time.Hour))},
		Known:    map[string]views.AllSessionRow{old: {Session: model.Session{SessionID: old, Name: "Older one"}}},
	}).Render(context.Background(), &b))
	_, earlier, ok := strings.Cut(b.String(), `id="asess-earlier"`)
	require.True(t, ok)
	assert.Equal(t, 2, strings.Count(earlier, `<li id="asess-`))
	for id, says := range map[string][]string{
		over: {"Import fix</a>", "state: offline", over + " · import-fix · 2026-05-04 08:00 → 10:00 · 41 events"},
		old:  {"Older one</a>", old + " · laptop · import-fix · 2026-05-02 08:00 → 10:00 · 41 events"},
	} {
		_, row, found := strings.Cut(earlier, `<li id="asess-`+id+`"`)
		require.True(t, found, id)
		row, _, _ = strings.Cut(row, "</li>")
		for _, want := range append(says, "&amp;s="+id, `title="`+id+`">`+id[:8]+`</span>`, "/t/DEMO-7") {
			assert.Contains(t, row, want)
		}
	}
}

// The browser tests cannot make hosted runs: they show the panel as drawn here.
// After a change of it run this test with WRITE_FIXTURES=1.
func TestSessions_ForTheBrowserTests(t *testing.T) {
	const page = "../../../tests/playwright/tests/fixtures/agent-sessions.html"
	html := panelHTML(t, busyHour(time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC))) + "\n"
	if os.Getenv("WRITE_FIXTURES") != "" {
		require.NoError(t, os.WriteFile(page, []byte(html), 0o600))
	}
	want, err := os.ReadFile(page)
	require.NoError(t, err)
	require.Equal(t, string(want), html, "the panel has changed: run this test with WRITE_FIXTURES=1")
}
