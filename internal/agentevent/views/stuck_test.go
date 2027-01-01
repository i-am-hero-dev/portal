package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	"iamhero.dev/pkg/utc"
)

func render(t *testing.T, v *views.AllSessionsView) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, views.AllSessions(*v).Render(context.Background(), &b))
	return b.String()
}

// opened renders the details of the first row of v.
func opened(t *testing.T, v *views.AllSessionsView) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, views.SessionDetail(views.DetailView{Row: v.Rows[0], View: *v}).Render(context.Background(), &b))
	return b.String()
}

func stuckRow(now time.Time, est model.Estimate, key string) views.AllSessionRow {
	id := bson.NewObjectID()
	s := model.Session{SessionID: "stuck0001", TaskID: &id, TaskKey: key, LastEventAt: now.Add(-20 * time.Minute)}
	return views.AllSessionRow{SessionRow: model.SessionRow{
		Session: s, State: model.LivenessPaused, Estimate: est, StuckAfter: 15 * time.Minute,
	}}
}

// A session estimated stuck is first in Live, labelled "probably stuck" and
// carries the three actions; the label of every other state says estimated.
func TestAllSessions_StuckRowShowsActions(t *testing.T) {
	now := utc.Now()
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{stuckRow(now, model.EstimateStuck, "DEMO-1")}}
	html := render(t, &v)
	assert.Contains(t, html, ">probably stuck</span>")
	assert.Contains(t, html, "1 probably stuck")
	html = opened(t, &v)
	assert.Contains(t, html, `hx-post="/sessions/stuck0001/stuck/nudge"`)
	assert.Contains(t, html, `rename<span class="sr-only">, session stuck000`, "the two are read as two words")
	assert.Contains(t, html, `<form data-say-unsent data-focus-after="stitle-btn-stuck0001" hx-post="/sessions/stuck0001/stuck/release"`, "Release gives the focus to the row")
	assert.Contains(t, html, `hx-post="/sessions/stuck0001/stuck/release"`)
	assert.Contains(t, html, `value="DEMO-1"`)
	assert.Contains(t, html, `href="/t/DEMO-1"`)
	assert.Contains(t, html, "hx-confirm=")
	assert.Contains(t, html, "estimated")
}

// A session waiting for the owner has a label, and no stuck actions.
func TestAllSessions_WaitingRowIsNotStuck(t *testing.T) {
	now := utc.Now()
	v := (views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{stuckRow(now, model.EstimateWaiting, "DEMO-1")}})
	html := render(t, &v) + opened(t, &v)
	assert.Contains(t, html, "waiting for you (estimated)")
	assert.NotContains(t, html, "/stuck/nudge")
}

// Waiting and stuck sessions are shown in Live even when their last event is
// older than an hour, and stuck ones come first.
func TestAllSessions_FlaggedRowsOutrankAndOutliveTheIdleCutoff(t *testing.T) {
	now := utc.Now()
	active := views.AllSessionRow{SessionRow: model.SessionRow{Session: model.Session{SessionID: "actv0001", LastEventAt: now}, State: model.LivenessActive, Estimate: model.EstimateActive}}
	old := stuckRow(now, model.EstimateStuck, "DEMO-2")
	old.State = model.LivenessIdle
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{active, old}}
	require.Len(t, v.Live(), 2)
	assert.Equal(t, "stuck0001", v.Live()[0].SessionID)
	assert.Empty(t, v.Idle())
}

// The task key and session id of a row are agent-written: they reach the page
// only through escaping.
func TestAllSessions_StuckRowEscapesAgentText(t *testing.T) {
	now := utc.Now()
	r := stuckRow(now, model.EstimateStuck, `X-1"><img src=x onerror=alert(1)>`)
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{r}}
	html := render(t, &v) + opened(t, &v)
	assert.NotContains(t, html, "<img src=x")
}

// Without a live channel Nudge is shown but off (the server would refuse it),
// and the line says how long and against which limit, not "ago".
func TestAllSessions_StuckRowNudgeNeedsAChannel(t *testing.T) {
	now := utc.Now()
	r := stuckRow(now, model.EstimateStuck, "DEMO-1")
	html := opened(t, &views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{r}})
	assert.Contains(t, html, "Silent for 20 min · limit 15 min")
	assert.NotContains(t, html, "min ago while")
	_, form, _ := strings.Cut(html, `hx-post="/sessions/stuck0001/stuck/nudge"`)
	form, _, _ = strings.Cut(form, "</form>")
	assert.Contains(t, form, ` disabled title="No iamhero channel`)

	seen := now.Add(-5 * time.Second)
	r.ChannelSeenAt = &seen
	html = opened(t, &views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{r}})
	_, form, _ = strings.Cut(html, `hx-post="/sessions/stuck0001/stuck/nudge"`)
	form, _, _ = strings.Cut(form, "</form>")
	assert.NotContains(t, form, ` disabled title="No iamhero channel`)
	assert.Contains(t, form, `id="snudge-stuck0001"`, "Nudge gets the focus back when it fails")
	assert.Contains(t, html, `<form data-say-unsent data-focus-after="stitle-btn-stuck0001" hx-post="/sessions/stuck0001/stuck/nudge"`)
}

// The result of an action is said on the page.
func TestAllSessions_ShowsTheActionNotice(t *testing.T) {
	now := utc.Now()
	html := opened(t, &views.AllSessionsView{Now: now, Notice: "Released DEMO-1 from session abc.", Rows: []views.AllSessionRow{stuckRow(now, model.EstimateStuck, "DEMO-1")}})
	assert.Contains(t, html, `role="status">Released DEMO-1`)
}

// "Open session" goes to the session's own entry on the task page, not just
// to the task, and an offline row (ended, or its machine gone) leaves Live.
func TestAllSessions_OpenSessionLinksToTheSessionOnItsTask(t *testing.T) {
	now := utc.Now()
	row := stuckRow(now, model.EstimateStuck, "DEMO-1")
	html := opened(t, &views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{row}})
	assert.Contains(t, html, `href="/t/DEMO-1#sess-`+row.TaskID.Hex()+`-stuck0001"`)
	assert.Contains(t, html, ">Open session</a>")
	assert.Contains(t, html, "t-stuck-acts")

	gone := stuckRow(now, model.EstimateOffline, "DEMO-1")
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{gone}}
	assert.Empty(t, v.Live())
	assert.Len(t, v.Idle(), 1)
}
