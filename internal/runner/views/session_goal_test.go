package views

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

func TestSessionGoal_States(t *testing.T) {
	launch := agent.GoalApplied{Version: 1, Method: agent.GoalBySystemPrompt}
	for _, c := range []struct {
		name string
		run  model.Run
		want []string
		not  string
	}{
		{"none", model.Run{State: model.RunRunning}, nil, "Goal"},
		{"in force", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 1}, Hosted: model.HostedState{Goal: launch}}, []string{"version 1 · given at its start", "up to date"}, "pending"},
		{"waits for the turn", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 3}, Hosted: model.HostedState{Goal: launch}}, []string{"pending", "version 3", "version 1 · given at its start", "when its turn ends"}, "one more turn"},
		{"extra turn", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 3, TurnFor: 3}, Hosted: model.HostedState{Goal: launch}}, []string{"pending", "one more turn was started for version 3", "no other turn"}, ""},
		{"extra turn took it", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 3, TurnFor: 3}, Hosted: model.HostedState{Goal: agent.GoalApplied{Version: 3, Method: agent.GoalByGuidance}}}, []string{"version 3 · sent while it worked", "one more turn"}, "pending"},
		{"stopping", model.Run{State: model.RunRunning, TaskStop: true, Goal: &model.SessionGoal{Version: 2}, Hosted: model.HostedState{Goal: launch}}, []string{"not applied", "stopping"}, "turn ends"},
		{"take over", model.Run{State: model.RunRunning, TakeOverAfter: true, Goal: &model.SessionGoal{Version: 2}, Hosted: model.HostedState{Goal: launch}}, []string{"not applied", "opens for you in herdr"}, "pending"},
		{"refused", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 2, Refused: 2}, Hosted: model.HostedState{Goal: launch}}, []string{"not applied", "could not take version 2"}, "pending"},
		{"turns used up", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 9, TurnFor: 8, Turns: 5}, Hosted: model.HostedState{Goal: launch}}, []string{"not applied", "5 extra turns"}, "pending"},
		{"last turn runs", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 9, TurnFor: 9, Turns: 5}, Hosted: model.HostedState{Goal: launch}}, []string{"pending", "one more turn was started"}, "not applied"},
		{"agent lost", model.Run{State: model.RunPreparing, KeeperIssue: model.KeeperLost, Goal: &model.SessionGoal{Version: 2}, Hosted: model.HostedState{Goal: launch}}, []string{"pending", "After a Retry"}, "turn ends"},
		{"lease lost", model.Run{State: model.RunOffline, KeeperIssue: model.KeeperExpired, Goal: &model.SessionGoal{Version: 2}, Hosted: model.HostedState{Goal: launch}}, []string{"not applied", "cannot go on"}, "Retry"},
		{"waits for an approval", model.Run{State: model.RunWaiting, Goal: &model.SessionGoal{Version: 2}, Hosted: model.HostedState{Goal: launch}}, []string{"pending", "when its turn ends"}, "when it starts"},
		{"not started", model.Run{State: model.RunQueued, Goal: &model.SessionGoal{Version: 1}}, []string{"pending", "when it starts", "none yet"}, "confirmed"},
		{"older runner", model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 1}}, []string{"pending", "has not confirmed a goal"}, "when it starts"},
		{"ended", model.Run{State: model.RunCleaned, Goal: &model.SessionGoal{Version: 2, TurnFor: 2}, Hosted: model.HostedState{Goal: launch}}, []string{"not applied", "ended before the agent got version 2"}, "pending"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var b strings.Builder
			c.run.Mode = model.ModeAuto
			require.NoError(t, SessionGoal(&c.run, false).Render(context.Background(), &b))
			for _, w := range c.want {
				require.Contains(t, b.String(), w)
			}
			if c.not != "" {
				require.NotContains(t, b.String(), c.not)
			}
		})
	}
	var b strings.Builder
	r := model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 1, Text: `<script>alert(1)</script>`}}
	require.NoError(t, SessionGoal(&r, true).Render(context.Background(), &b))
	require.NotContains(t, b.String(), "<script>")
}

// The page has the block once, a refresh redraws it only when it changed, and
// the extra turn is named for what it is.
func TestSessionGoal_OnThePage(t *testing.T) {
	r := &model.Run{State: model.RunRunning, Goal: &model.SessionGoal{Version: 3, TurnFor: 3}}
	d := StoredSession(r, nil, agent.Capabilities{}, false)
	d.Messages.Compose = true
	d.Messages.Sent = []proto.SessionCommand{{ID: "c1", Kind: proto.CommandGoalTurn, State: proto.CommandExecuted, Text: "The goal of this session changed to version 3"}}
	page := func(c templ.Component) string {
		var b bytes.Buffer
		require.NoError(t, c.Render(context.Background(), &b))
		return b.String()
	}
	html := strings.ReplaceAll(page(SessionPage(d)), "&#34;", `"`)
	require.Equal(t, 1, strings.Count(html, `id="runner-session-goal"`))
	require.Contains(t, html, "<strong>Goal changed</strong>")
	require.Contains(t, html, `"goal":"`+GoalVersion(r)+`"`)
	require.Contains(t, page(SessionUpdate(d)), `id="runner-session-goal" hx-swap-oob="outerHTML"`)
	d.SameGoal = true
	require.NotContains(t, page(SessionUpdate(d)), "runner-session-goal")

	before := GoalVersion(r)
	r.Hosted.Goal = agent.GoalApplied{Version: 3, Method: agent.GoalByGuidance}
	require.NotEqual(t, before, GoalVersion(r), "applied is news too")
	require.Empty(t, GoalVersion(&model.Run{}))
}
