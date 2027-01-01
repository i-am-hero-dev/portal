package views

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/pkg/utc"
)

func TestRecoveryLabels(t *testing.T) {
	for _, tc := range []struct{ state, issue, label string }{
		{model.RunRunning, model.KeeperBlocked, "needs you: Retry"},
		{model.RunFailed, model.KeeperMissing, "failed"},
		{model.RunOffline, model.KeeperExpired, "needs you: cannot continue"},
	} {
		r := &model.Run{State: tc.state, KeeperIssue: tc.issue}
		require.Contains(t, runStateLabel(r), tc.label)
		var buf bytes.Buffer
		offline := tc.state == model.RunOffline
		page := StoredSession(r, nil, agent.Capabilities{Keep: true}, offline)
		page.Messages = MessagesOf(&service.SessionSnapshot{Run: r, Offline: offline}, "alice")
		require.NoError(t, SessionPage(page).Render(t.Context(), &buf))
		require.Contains(t, buf.String(), tc.label)
		require.Contains(t, buf.String(), model.RecoveryReason(tc.issue))
	}
}

// The page says when iamhero ends a run that waits for a person.
func TestRecovery_SaysWhenTheRunEnds(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	panel := func(change func(r *model.Run)) (string, string) {
		r := &model.Run{State: model.RunRunning, KeeperSession: true, KeeperIssue: model.KeeperLost, Orchestration: model.Orchestration{Slot: "executor-1", LostAt: &at}}
		change(r)
		d := MessagesOf(&service.SessionSnapshot{Run: r}, "alice")
		var buf bytes.Buffer
		require.NoError(t, SessionMessages(d, false).Render(t.Context(), &buf))
		return strings.Join(strings.Fields(buf.String()), " "), d.Version()
	}
	const ends = `The orchestrator started this run, so iamhero ends it at <time class="tabular-nums whitespace-nowrap" datetime="2026-01-02T03:15:00Z">03:15 UTC</time>`

	lost, version := panel(func(*model.Run) {})
	require.Contains(t, lost, "before the work goes on. "+ends+", unless it is working again by then.")
	require.Contains(t, lost, "Retry")
	_, later := panel(func(r *model.Run) { l := at.Add(time.Minute); r.LostAt = &l })
	require.NotEqual(t, version, later, "a page that is open gets the new time")

	gone, _ := panel(func(r *model.Run) { r.State, r.KeeperIssue = model.RunOffline, model.KeeperExpired })
	require.Contains(t, gone, `gave this session up. It cannot be continued. iamhero ends it at <time class="tabular-nums whitespace-nowrap" datetime="2026-01-02T03:15:00Z">03:15 UTC</time>.</p>`)
	require.NotContains(t, gone, ">Retry<")
	require.NotContains(t, gone, "Stop the run", "one instruction, not two")

	away, _ := panel(func(r *model.Run) { r.State, r.KeeperIssue = model.RunOffline, "" })
	require.Contains(t, away, "Its computer is away. "+ends+", unless its computer is back by then.")

	for name, change := range map[string]func(r *model.Run){
		"a person's run waits": func(r *model.Run) { r.Slot = "" },
		"it was ended":         func(r *model.Run) { r.State = model.RunFailed },
		"it works":             func(r *model.Run) { r.KeeperIssue = "" },
	} {
		html, _ := panel(change)
		require.NotContains(t, html, "iamhero ends it", name)
	}
}

// A failing stop shows over the keeper's Retry and while the run is stopping.
func TestStopStuckLabel(t *testing.T) {
	r := &model.Run{State: model.RunRunning, KeeperIssue: model.KeeperBlocked, CancelRequested: true, StopFailures: model.StopFailuresShown}
	require.Equal(t, model.StopStuckLabel, runStateLabel(r))
	require.Equal(t, "t-s-amber", runChip(r))
	var buf bytes.Buffer
	require.NoError(t, runState(r).Render(t.Context(), &buf))
	require.Contains(t, buf.String(), model.StopStuckReason)
	buf.Reset() // with the machine offline too: the chip, not a "last known" line
	require.NoError(t, SessionPage(StoredSession(r, nil, agent.Capabilities{Keep: true}, true)).Render(t.Context(), &buf))
	require.Contains(t, buf.String(), model.StopStuckReason)
	require.NotContains(t, buf.String(), "last known")
	r.StopFailures--
	require.NotContains(t, runStateLabel(r), "stop failing")
	r.State, r.StopFailures = model.RunCleaned, model.StopFailuresShown
	require.NotContains(t, runStateLabel(r), "stop failing", "the session ended after all")
}

// The page of the session says the same as the card of the orchestrator.
func TestRunState_WaitsForAPlace(t *testing.T) {
	now := utc.Now()
	r := &model.Run{State: model.RunRunning, Orchestrator: &model.OrchestratorJob{Tick: &model.Tick{At: now.Add(-time.Hour), FullAt: &now}}}
	for _, r.Others = range []bool{false, true} {
		require.Equal(t, "waits for a free place", runStateLabel(r))
		require.Equal(t, "t-s-out", runChip(r))
	}
	r.Orchestrator.Tick.TakenAt = &now
	require.Equal(t, model.RunRunning, runStateLabel(r))
	require.Equal(t, "t-c-teal", runChip(r))
}
