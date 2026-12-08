package views

import (
	"fmt"
	"strconv"
	"time"

	"iamhero.dev/internal/agentevent/model"
)

// LivenessView is "is an agent working on this task" ready to render: the
// state class, the glyph, the sentence and the short form for list rows.
// Tool and Machine come from agent-written hook data; templ escapes them.
type LivenessView struct {
	// State is "active", "paused" or "idle"; it picks the colour class.
	State string
	// Glyph is the state mark: ● active, ◐ paused, ○ idle.
	Glyph string
	// Text is the full sentence ("agent active 2 min ago · Bash · Studio").
	Text string
}

// BuildLiveness turns the domain value into a view at now.
func BuildLiveness(l model.Liveness, now time.Time) LivenessView {
	ago := ageText(now.Sub(l.LastEventAt))
	v := LivenessView{State: string(l.State)}
	switch l.State {
	case model.LivenessActive:
		v.Glyph, v.Text = "●", "agent active "+agoSuffix(ago)
	case model.LivenessPaused:
		v.Glyph, v.Text = "◐", "paused "+ago
	default:
		v.Glyph, v.Text = "○", "nobody working · last "+agoSuffix(ago)
	}
	// Only a live session has a meaningful "what it is doing now".
	if l.State != model.LivenessIdle {
		if tool := model.ShortTool(l.LastTool); tool != "" {
			v.Text += " · " + tool
		}
		if l.Machine != "" {
			v.Text += " · " + l.Machine
		}
	}
	if l.Sessions > 1 {
		v.Text += fmt.Sprintf(" · %d sessions", l.Sessions)
	}
	return v
}

// ageText renders an age as "just now", "23 min", "3 h" or "2 d".
func ageText(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "<1 min"
	case d < time.Hour:
		return strconv.Itoa(int(d.Minutes())) + " min"
	case d < 48*time.Hour:
		return strconv.Itoa(int(d.Hours())) + " h"
	}
	return strconv.Itoa(int(d.Hours())/24) + " d"
}

// agoSuffix adds "ago" except to the sub-minute case ("just now").
func agoSuffix(age string) string {
	if age == "<1 min" {
		return "just now"
	}
	return age + " ago"
}

// liveTrigger: the line refreshes on push (task or agent activity), on a
// click of its dot, and - while the agent is active or paused - every 5
// minutes, because those states decay with time (active -> paused -> idle)
// without any event. Without the push stream it polls every minute.
func liveTrigger(taskID, state string) string {
	t := "task-changed from:body, fresh-refresh, " + pushTriggers(taskID) + ", " + offlinePollFast
	if state == string(model.LivenessIdle) {
		return t
	}
	return t + ", every 5m"
}
