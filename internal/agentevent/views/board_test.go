package views_test

import (
	"bytes"
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

const img = `<img src=x onerror=alert(1)>`

func activeRow(id string, now time.Time, change func(r *views.AllSessionRow)) views.AllSessionRow {
	r := views.AllSessionRow{BoardRow: model.BoardRow{SessionRow: model.SessionRow{
		Session: model.Session{SessionID: id, LastEventAt: now, CreatedAt: now.Add(-90 * time.Minute)},
		State:   model.LivenessActive, Estimate: model.EstimateActive,
	}}}
	change(&r)
	return r
}

func hostedRun(now time.Time, change func(r *runnermodel.Run)) *runnermodel.Run {
	r := &runnermodel.Run{
		ID: bson.NewObjectID(), TaskKey: "DEMO-7", Title: "Hosted work", State: runnermodel.RunRunning, KeeperSession: true,
		RunnerName: "studio", CreatedAt: now.Add(-time.Hour), UpdatedAt: now,
	}
	change(r)
	return r
}

func role(key string, r model.Role) []model.ProjectRole {
	return []model.ProjectRole{{Key: key, Role: r}}
}

var groupHead = regexp.MustCompile(`(?s)<details id="sgrp-([^"]+)"`)

// The lines stand by project and then by what they do; the project of a session
// that needs the owner comes first.
func TestBoard_GroupsByProjectAndKind(t *testing.T) {
	now := utc.Now()
	ref := func(key string) []model.ProjectRef { return []model.ProjectRef{{ID: bson.NewObjectID(), Key: key}} }
	html := render(t, &views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{
		activeRow("plain", now, func(r *views.AllSessionRow) { r.Projects = ref("DEMO") }),
		activeRow("reviewer", now, func(r *views.AllSessionRow) { r.Projects, r.Roles = ref("DEMO"), role("DEMO", model.RoleReviews) }),
		activeRow("worker", now, func(r *views.AllSessionRow) { r.Projects, r.Roles = ref("DEMO"), role("DEMO", model.RoleTasks) }),
		activeRow("asks", now, func(r *views.AllSessionRow) { r.TaskKey, r.Estimate = "SHOP-1", model.EstimateWaiting }),
		activeRow("nowhere", now, func(r *views.AllSessionRow) { r.ProjectsKnown = true }),
	}, Runs: []*runnermodel.Run{
		hostedRun(now, func(*runnermodel.Run) {}),
		hostedRun(now, func(r *runnermodel.Run) {
			r.State, r.CreatedAt, r.UpdatedAt = runnermodel.RunCleaned, now.Add(-4*time.Hour), now.Add(-3*time.Hour)
		}),
		hostedRun(now, func(r *runnermodel.Run) {
			r.State, r.CreatedAt, r.UpdatedAt = runnermodel.RunExited, now.Add(-4*time.Hour), now.Add(-3*time.Hour)
		}),
	}})
	heads := groupHead.FindAllStringSubmatch(html, -1)
	got := make([]string, 0, len(heads))
	for _, m := range heads {
		got = append(got, m[1])
	}
	assert.Equal(t, []string{"SHOP-tasks", "DEMO-tasks", "DEMO-reviews", "DEMO-other%20sessions", "DEMO-hosted%20runs", "-other%20sessions"}, got)
	live, idle, ok := strings.Cut(html, `id="sessions-idle"`)
	require.True(t, ok)
	assert.Contains(t, live, "6</span>", "five sessions and a run")
	assert.Contains(t, live, "1h 30m")
	assert.Equal(t, 2, strings.Count(idle, `class="t-srow"`), "the run that ended hours ago, and one that only waits for its clean-up")
}

// The page asks for no details but those the address names, and says when it
// names a session that is not listed.
func TestBoard_OnlyTheOpenLineLoads(t *testing.T) {
	now := utc.Now()
	v := views.AllSessionsView{Now: now, Project: "DEMO", Rows: []views.AllSessionRow{
		activeRow("a", now, func(*views.AllSessionRow) {}), activeRow("b", now, func(*views.AllSessionRow) {}),
	}}
	assert.NotContains(t, render(t, &v), `hx-trigger="load`)
	assert.Contains(t, render(t, &v), `hx-get="/sessions?project=DEMO"`)
	v.Open = "b"
	html := render(t, &v)
	assert.Equal(t, 1, strings.Count(html, `hx-trigger="load, open-detail"`))
	assert.Contains(t, html, `data-detail="b" open`)
	assert.NotContains(t, html, "The session of this link")
	v.Open = "gone"
	assert.Contains(t, render(t, &v), "The session of this link is not listed")
}

func TestBoard_NoVisibleTab(t *testing.T) {
	now := utc.Now()
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{activeRow("a", now, func(r *views.AllSessionRow) {
		r.Machine, r.Process = "laptop", &model.Process{PID: 42, TTY: "ttys001", Parent: "herdr-core", Herdr: "t7"}
	})}}
	assert.Contains(t, render(t, &v), ">no tab</span>")
	html := opened(t, &v)
	assert.Contains(t, html, "laptop · ttys001 · process 42 · Herdr terminal t7")
	assert.Contains(t, html, "started by herdr-core")
	assert.Contains(t, html, `data-dialog-open="help-no-tab"`)
	v.Rows[0].Process.Parent = "zsh"
	assert.NotContains(t, render(t, &v)+opened(t, &v), "help-no-tab")
}

func TestBoard_Totals(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	used := func(partial bool) *model.SessionTokens {
		return &model.SessionTokens{Partial: partial,
			Models: []model.ModelTokens{{Model: "claude-opus-5-6", Tokens: model.Tokens{In: 100_000, CacheRead: 900_000}, USD: 2, Priced: true}},
			Hours:  []model.HourPrice{{Hour: now.Add(-24 * time.Hour), USD: 5}, {Hour: now, USD: 1.5}}}
	}
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{
		activeRow("a", now, func(r *views.AllSessionRow) { r.Tokens = used(true) }),
		activeRow("b", now, func(*views.AllSessionRow) {}),
	}, Runs: []*runnermodel.Run{hostedRun(now, func(r *runnermodel.Run) {
		r.Hosted.CostUSD, r.Hosted.CostHours = 0.5, []runnermodel.HourCost{{Hour: now, USD: 0.5}}
	})}}
	html := render(t, &v)
	assert.Contains(t, html, "<dt>tokens</dt><dd>1.0M</dd>")
	assert.Contains(t, html, "<dt>read from cache</dt><dd>90%</dd>")
	assert.Contains(t, html, "<dt>spent today, UTC</dt><dd>at least $2.00</dd>", "yesterday is not in it, the hosted run is")
	assert.Contains(t, html, "1 session sent no token counts, 1 session sent only the newest part, 1 hosted run without token counts")
}

// The price of a hosted run can be incomplete though its tokens are known.
func TestBoard_TotalsWithAnIncompletePrice(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	run := func(usd float64, partial bool, at time.Time) *runnermodel.Run {
		return hostedRun(at, func(r *runnermodel.Run) {
			used := []runnermodel.StepModel{{Model: "gpt-6.3-astra", In: 1000, USD: usd}}
			r.SessionHigh = 1
			r.Hosted.Apply(runnermodel.SessionEvent{Seq: 1, Kind: "turn_end", Cost: usd, Used: &runnermodel.TurnUsage{Models: used, CostPartial: partial}}, at)
		})
	}
	yesterday := now.Add(-20 * time.Hour)
	const gap = "The sums are a lower bound: 1 hosted run without a full price."
	for name, tc := range map[string]struct {
		runs  []*runnermodel.Run
		today string
		gap   bool
	}{
		"a full price":           {[]*runnermodel.Run{run(0.4, false, now)}, "$0.40", false},
		"a part has none":        {[]*runnermodel.Run{run(0.4, true, now)}, "at least $0.40", true},
		"no price at all":        {[]*runnermodel.Run{run(0, true, now)}, "not known", true},
		"incomplete yesterday":   {[]*runnermodel.Run{run(0.4, false, now), run(0.3, true, yesterday)}, "$0.40", true},
		"it has not started yet": {[]*runnermodel.Run{run(0.4, false, now), hostedRun(now, func(r *runnermodel.Run) { r.Hosted.Usage = []runnermodel.StepModel{{In: 1}} })}, "$0.40", false},
	} {
		t.Run(name, func(t *testing.T) {
			html := render(t, &views.AllSessionsView{Now: now, Runs: tc.runs})
			assert.Contains(t, html, "<dt>spent today, UTC</dt><dd>"+tc.today+"</dd>")
			assert.Equal(t, tc.gap, strings.Contains(html, gap))
			assert.NotContains(t, html, "without token counts")
		})
	}
}

// A model without a price makes the sums of an open session a lower bound too.
func TestBoard_TotalsWithAModelWithoutAPrice(t *testing.T) {
	now := time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	html := render(t, &views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{activeRow("a", now, func(r *views.AllSessionRow) {
		r.Tokens = &model.SessionTokens{Models: []model.ModelTokens{{Model: "new-model", Tokens: model.Tokens{In: 1000}, Answers: 1}}}
	})}})
	assert.Contains(t, html, "<dt>spent today, UTC</dt><dd>not known</dd>")
	assert.Contains(t, html, "lower bound: 1 session used a model without a known price.")
}

// Everything an agent wrote is text: on the page, in the details, in the log.
func TestBoard_EscapesAgentText(t *testing.T) {
	now := utc.Now()
	log := []model.Activity{{At: now, Tool: img, Summary: img + " [x](javascript:alert(1))", Failed: true}}
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{activeRow("a", now, func(r *views.AllSessionRow) {
		r.Name, r.TaskKey, r.Process = img, img, &model.Process{App: img, TTY: img, Parent: img, Herdr: img}
	})}, Runs: []*runnermodel.Run{hostedRun(now, func(r *runnermodel.Run) { r.Title, r.TaskKey, r.RunnerName = img, img, img })}}
	var b bytes.Buffer
	require.NoError(t, views.AllSessions(v).Render(context.Background(), &b))
	require.NoError(t, views.SessionDetail(views.DetailView{Row: v.Rows[0], Log: log, View: v}).Render(context.Background(), &b))
	require.NoError(t, views.HostedDetail(views.HostedView{Run: v.Runs[0], Log: log, Now: now}).Render(context.Background(), &b))
	require.NoError(t, views.Sessions(views.SessionsView{ProjectID: "abc", ProjectKey: "DEMO", Recent: v.LastHour(), Now: now}).Render(context.Background(), &b))
	assert.NotContains(t, b.String(), "<img src=x")
	assert.NotContains(t, b.String(), `href="javascript:`)
	assert.Equal(t, 2, strings.Count(b.String(), `<li class="t-slog-bad">`), "an error is marked")
}

// The project's panel: who works now, with role and place; older ones folded.
func TestSessions_LastHourAndEarlier(t *testing.T) {
	now := utc.Now()
	v := views.AllSessionsView{Now: now, Project: "DEMO", Rows: []views.AllSessionRow{
		activeRow("now", now, func(r *views.AllSessionRow) {
			r.Name, r.TaskKey, r.Roles, r.Machine = "Works now", "DEMO-1", role("DEMO", model.RoleTasks), "laptop"
			r.Process = &model.Process{PID: 7, TTY: "ttys002", App: "ghostty", Parent: "zsh"}
		}),
		activeRow("old", now.Add(-2*time.Hour), func(*views.AllSessionRow) {}),
	}, Runs: []*runnermodel.Run{hostedRun(now, func(*runnermodel.Run) {})}}
	var b bytes.Buffer
	require.NoError(t, views.Sessions(views.SessionsView{ProjectID: "abc", ProjectKey: "DEMO", Recent: v.LastHour(), Now: now,
		Sessions: []model.ProjectSession{{SessionID: "now"}, {SessionID: "old"}}}).Render(context.Background(), &b))
	recent, earlier, ok := strings.Cut(b.String(), `id="asess-earlier"`)
	require.True(t, ok)
	for _, want := range []string{"Works now", "DEMO-1", "orchestrator gives it tasks", "laptop · ghostty · ttys002 · process 7", "hosted by the runner on studio", `href="/sessions?project=DEMO&amp;s=now"`} {
		assert.Contains(t, recent, want)
	}
	assert.NotContains(t, recent, `id="asess-old"`)
	assert.Contains(t, earlier, `id="asess-old"`)
	assert.NotContains(t, earlier, `id="asess-now"`)
}

// The same session gets tasks in one project and reviews in another: each project
// says what it does there, the opened line says both.
func TestBoard_RoleOfTheProjectOnThePage(t *testing.T) {
	now := utc.Now()
	row := activeRow("both", now, func(r *views.AllSessionRow) {
		r.Roles = append(role("DEMO", model.RoleTasks), role("SHOP", model.RoleReviews)...)
	})
	for key, want := range map[string][2]string{"DEMO": {"DEMO-tasks", "orchestrator gives it tasks"}, "SHOP": {"SHOP-reviews", "orchestrator only reviews"}} {
		v := views.AllSessionsView{Now: now, Project: key, Rows: []views.AllSessionRow{row}}
		assert.Contains(t, render(t, &v), `id="sgrp-`+want[0]+`"`)
		require.Len(t, v.LastHour(), 1)
		assert.Equal(t, want[1], v.LastHour()[0].Role)
	}
	var b bytes.Buffer
	require.NoError(t, views.SessionDetail(views.DetailView{Row: row, View: views.AllSessionsView{Now: now}}).Render(context.Background(), &b))
	assert.Contains(t, b.String(), "DEMO: gives it tasks · SHOP: only reviews")
}
