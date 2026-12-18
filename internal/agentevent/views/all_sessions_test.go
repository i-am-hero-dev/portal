package views_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/views"
	"iamhero.dev/pkg/utc"
)

// Machine, folder, branch and message text come from hooks and agents:
// none of it may come out as live markup.
func TestAllSessions_EscapesAgentText(t *testing.T) {
	const img = `<img src=x onerror=alert(1)>`
	now := utc.Now()
	v := views.AllSessionsView{Now: now, Dispatch: true, Rows: []views.AllSessionRow{{
		SessionRow: model.SessionRow{Session: model.Session{
			SessionID: "s-1", Machine: img, Cwd: "/x/<script>alert(1)</script>", GitBranch: img, LastEventAt: now,
		}, State: model.LivenessActive},
		Messages: []views.SentMessage{{Text: img + " [x](javascript:alert(1))", By: "<script>", CreatedAt: now.Add(-time.Minute)}},
	}}}
	var b bytes.Buffer
	require.NoError(t, views.AllSessions(v).Render(context.Background(), &b))
	html := b.String()
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>")
	assert.NotContains(t, html, `href="javascript:`)
	assert.Contains(t, html, "&lt;img src=x")

	b.Reset()
	d := views.DispatchView{Reply: img, Sent: []views.DispatchSent{{SessionID: "s-1", Machine: img, Text: "<script>x</script>"}}}
	require.NoError(t, views.DispatchPanel(d).Render(context.Background(), &b))
	assert.NotContains(t, b.String(), "<img src=x")
	assert.NotContains(t, b.String(), "<script>")
}

// A reply shows the reply chip and the agent's name, escaped, and no
// delivery state; the page has its help sheet.
func TestAllSessions_ShowsReply(t *testing.T) {
	now := utc.Now()
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{{
		SessionRow: model.SessionRow{Session: model.Session{SessionID: "s-1", LastEventAt: now}, State: model.LivenessIdle},
		Messages: []views.SentMessage{
			{Text: "done <img src=x onerror=alert(1)>", By: "agent <script>", CreatedAt: now, Reply: true},
			{Text: "status?", By: "the owner", CreatedAt: now.Add(-time.Minute)},
		},
	}}}
	var b bytes.Buffer
	require.NoError(t, views.AllSessions(v).Render(context.Background(), &b))
	html := b.String()
	assert.Contains(t, html, `class="t-srow-reply"`)
	assert.Contains(t, html, `reply_to_owner"><span aria-hidden="true">◆ </span>reply</span>`)
	assert.Contains(t, html, "done &lt;img src=x")
	assert.NotContains(t, html, "<img src=x")
	assert.NotContains(t, html, "<script>")
	assert.Contains(t, html, `id="help-sessions"`)
	assert.Contains(t, html, "reply_to_owner")
}

// A session whose channel polled recently shows "instant" and a working
// form; one whose channel went quiet (or never existed) shows "no channel",
// the reason, and a form that cannot be submitted.
func TestAllSessions_ShowsChannelState(t *testing.T) {
	now := utc.Now()
	fresh, stale := now.Add(-5*time.Second), now.Add(-2*time.Minute)
	row := func(id string, seen *time.Time) views.AllSessionRow {
		return views.AllSessionRow{SessionRow: model.SessionRow{Session: model.Session{
			SessionID: id, LastEventAt: now, ChannelSeenAt: seen,
		}, State: model.LivenessPaused}}
	}
	render := func(r views.AllSessionRow) string {
		var b bytes.Buffer
		require.NoError(t, views.AllSessions(views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{r}}).Render(context.Background(), &b))
		// Only the rows: the help sheet shows every chip as an example.
		_, rows, _ := strings.Cut(b.String(), "</dialog>")
		return rows
	}
	live := render(row("a", &fresh))
	assert.Contains(t, live, ">instant<")
	assert.Contains(t, live, `hx-post="/sessions/a/messages"`)
	assert.NotContains(t, live, "disabled")
	for _, seen := range []*time.Time{&stale, nil} {
		html := render(row("b", seen))
		assert.Contains(t, html, ">no channel<")
		assert.Contains(t, html, "cannot receive messages")
		assert.NotContains(t, html, `/messages"`, "no way to send to a session without a channel")
		assert.Contains(t, html, "disabled")
	}
}

// A message queued before the channel went away is "not delivered" (it will
// not arrive until a restart), not "waiting" as for a session with a channel.
func TestAllSessions_UndeliveredWithoutChannel(t *testing.T) {
	now := utc.Now()
	fresh := now.Add(-5 * time.Second)
	row := func(seen *time.Time) views.AllSessionRow {
		return views.AllSessionRow{
			SessionRow: model.SessionRow{Session: model.Session{SessionID: "s-1", LastEventAt: now, ChannelSeenAt: seen}, State: model.LivenessPaused},
			Messages:   []views.SentMessage{{Text: "hi", By: "the owner", CreatedAt: now}},
		}
	}
	render := func(r views.AllSessionRow) string {
		var b bytes.Buffer
		require.NoError(t, views.AllSessions(views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{r}}).Render(context.Background(), &b))
		// Only the rows: the help sheet shows every chip as an example.
		_, rows, _ := strings.Cut(b.String(), "</dialog>")
		return rows
	}
	assert.Contains(t, render(row(&fresh)), ">waiting<")
	html := render(row(nil))
	assert.Contains(t, html, ">not delivered<")
	assert.NotContains(t, html, ">waiting<")
}

// A named session shows its name (the owner's title first), the short id
// beside it, and a rename form; names are agent-written and escaped.
func TestAllSessions_ShowsSessionName(t *testing.T) {
	now := utc.Now()
	row := func(name, title string) string {
		v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{{
			SessionRow: model.SessionRow{Session: model.Session{SessionID: "abcdef1234", LastEventAt: now, Name: name, Title: title}, State: model.LivenessIdle},
		}}}
		var b bytes.Buffer
		require.NoError(t, views.AllSessions(v).Render(context.Background(), &b))
		_, rows, _ := strings.Cut(b.String(), "</dialog>")
		return rows
	}
	html := row("Fix login <img src=x onerror=alert(1)>", "")
	assert.Contains(t, html, ">Fix login &lt;img src=x")
	assert.NotContains(t, html, "<img src=x")
	assert.Contains(t, html, `title="abcdef1234">abcdef12</span>`)
	assert.Contains(t, html, `hx-post="/sessions/abcdef1234/title"`)
	assert.NotContains(t, html, `name="reset"`, "nothing to reset without a title")

	html = row("Fix login", "Login bug")
	assert.Contains(t, html, ">Login bug</b>", "the owner's title wins")
	assert.Contains(t, html, `name="reset"`)
	assert.Contains(t, html, "Claude Code's name: Fix login")
}

// Live sessions come first in their own panel; idle ones are one folded
// line each, with no form and no no-channel hint; their text is escaped.
func TestAllSessions_LiveAndIdlePanels(t *testing.T) {
	now := utc.Now()
	row := func(id string, st model.LivenessState, name string) views.AllSessionRow {
		return views.AllSessionRow{SessionRow: model.SessionRow{Session: model.Session{SessionID: id, LastEventAt: now, Name: name}, State: st}}
	}
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{
		row("idle0001", model.LivenessIdle, "<img src=x onerror=alert(1)>"),
		row("paus0001", model.LivenessPaused, ""),
		row("actv0001", model.LivenessActive, ""),
	}}
	assert.Equal(t, []string{"actv0001", "paus0001"}, []string{v.Live()[0].SessionID, v.Live()[1].SessionID})

	var b bytes.Buffer
	require.NoError(t, views.AllSessions(v).Render(context.Background(), &b))
	_, html, _ := strings.Cut(b.String(), "</dialog>")
	live, idle, ok := strings.Cut(html, `id="sessions-idle"`)
	require.True(t, ok, "an Idle panel")
	assert.Contains(t, b.String(), "· 1 active · 1 paused")
	assert.Contains(t, live, `id="sess-actv0001"`)
	assert.NotContains(t, live, "idle0001")
	assert.Contains(t, idle, `id="sidle-idle0001" data-keep-open`)
	assert.NotContains(t, idle, "/messages\"", "no send form without a channel")
	assert.NotContains(t, idle, views.NoChannelHint)
	assert.NotContains(t, idle, "<img src=x")
	assert.Contains(t, idle, "&lt;img src=x")
}

// Runner deliveries show sent until the session's hook confirms the read,
// and a broken-off write shows unsure.
func TestAllSessions_RunnerDeliveryStates(t *testing.T) {
	now := utc.Now()
	at := now.Add(-time.Minute)
	v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{{
		SessionRow: model.SessionRow{Session: model.Session{SessionID: "s-1", LastEventAt: now}, State: model.LivenessIdle},
		Messages: []views.SentMessage{
			{Text: "m-read", By: "the owner", CreatedAt: at, Delivered: &at, Via: "runner", Seen: &now},
			{Text: "m-sent", By: "the owner", CreatedAt: at, Delivered: &at, Via: "runner"},
			{Text: "m-unsure", By: "the owner", CreatedAt: at, Uncertain: &at},
		},
	}}}
	var b bytes.Buffer
	require.NoError(t, views.AllSessions(v).Render(context.Background(), &b))
	html := b.String()
	assert.Contains(t, html, `">read</span>`)
	assert.Contains(t, html, `">sent</span>`)
	assert.Contains(t, html, `">unsure</span>`)
}

// A runner write unread past SeenTimeout shows "not read"; just before it
// still shows sent, and a late read shows read.
func TestAllSessions_UnreadAfterTimeout(t *testing.T) {
	now := utc.Now()
	before := now.Add(-views.SeenTimeout + time.Minute)
	after := now.Add(-views.SeenTimeout - time.Minute)
	render := func(m views.SentMessage) string {
		v := views.AllSessionsView{Now: now, Rows: []views.AllSessionRow{{
			SessionRow: model.SessionRow{Session: model.Session{SessionID: "s-1", LastEventAt: now}, State: model.LivenessIdle},
			Messages:   []views.SentMessage{m},
		}}}
		var b bytes.Buffer
		require.NoError(t, views.AllSessions(v).Render(context.Background(), &b))
		return b.String()
	}
	assert.Contains(t, render(views.SentMessage{Text: "x", Delivered: &before, Via: "runner"}), `">sent</span>`)
	assert.Contains(t, render(views.SentMessage{Text: "x", Delivered: &after, Via: "runner"}), `">not picked up</span>`)
	assert.Contains(t, render(views.SentMessage{Text: "x", Delivered: &after, Via: "runner", Seen: &now}), `">read</span>`)
}
