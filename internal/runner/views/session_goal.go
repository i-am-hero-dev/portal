package views

import (
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/service"
)

// goalView is the goal block of the session page, in words.
type goalView struct {
	Wanted    int64
	At        time.Time
	Applied   string // what the agent has, "" when it has none
	Chip      string
	ChipClass string
	Note      string
	Text      string
	// Readable: Text was taken apart into Task and Rules.
	Readable bool
	Task     service.GoalTask
	Rules    string
}

// GoalVersion changes whenever the goal block would look different.
func GoalVersion(r *model.Run) string {
	v := goalOf(r)
	if v == nil {
		return ""
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%+v", *v))
	return fmt.Sprintf("%x", sum[:8])
}

// goalMethod says how the agent got a version.
func goalMethod(m agent.GoalMethod) string {
	switch m {
	case agent.GoalBySystemPrompt:
		return "given at its start (system prompt)"
	case agent.GoalByGuidance:
		return "sent while it worked (live guidance)"
	}
	return string(m)
}

// goalOf describes the goal of r, nil when there is nothing to show.
func goalOf(r *model.Run) *goalView {
	if r.Goal == nil {
		return nil
	}
	g, has := r.Goal, r.Hosted.Goal
	v := &goalView{Wanted: g.Version, At: g.At.UTC(), Text: g.Text, Chip: "up to date", ChipClass: "t-c-teal"}
	v.Rules, v.Task, v.Readable = service.ReadGoal(g.Text)
	if has.Version > 0 {
		v.Applied = fmt.Sprintf("version %d · %s", has.Version, goalMethod(has.Method))
	}
	if !r.GoalPending() {
		if g.TurnFor == g.Version {
			v.Note = fmt.Sprintf("The goal changed to version %d, so the agent was given one more turn.", g.Version)
		}
		return v
	}
	v.ChipClass = chipAmber
	if why := goalNever(r); why != "" {
		v.Chip, v.Note = "not applied", why
		return v
	}
	v.Chip, v.Note = "pending", goalNext(r)
	return v
}

// goalNever says why the agent will not get the newest version, "" when it
// still can.
func goalNever(r *model.Run) string {
	g := r.Goal
	switch {
	case !model.IsLive(r.State) || r.State == model.RunExited:
		return fmt.Sprintf("The session ended before the agent got version %d.", g.Version)
	case r.CancelRequested || r.TaskStop:
		return "The session is stopping, so the agent does not get the new goal."
	case r.State == model.RunOffline || r.KeeperIssue != "" && r.KeeperIssue != model.KeeperLost && r.KeeperIssue != model.KeeperBlocked:
		return fmt.Sprintf("The session cannot go on, so the agent does not get version %d. Stop the run on the task page and start a new one.", g.Version)
	case r.TakeOverAfter:
		return "This session opens for you in herdr, so iamhero starts no further turn for the new goal. If the agent has not got it, tell it there."
	case g.Refused == g.Version:
		return fmt.Sprintf("The session could not take version %d. Start a new run to work toward it.", g.Version)
	case g.TurnFor != g.Version && g.Turns >= model.MaxGoalTurns:
		return fmt.Sprintf("This session already got %d extra turns for changed goals, which is the limit. Start a new run to work toward version %d.", g.Turns, g.Version)
	}
	return ""
}

// goalNext says when the agent gets the newest version.
func goalNext(r *model.Run) string {
	g := r.Goal
	switch {
	case r.KeeperIssue != "":
		return fmt.Sprintf("The session lost its agent. After a Retry it starts with version %d.", g.Version)
	case g.TurnFor == g.Version:
		return fmt.Sprintf("The goal changed, so one more turn was started for version %d. If the agent does not take it, no other turn is started.", g.Version)
	case r.State == model.RunQueued || r.State == model.RunPreparing:
		return "The agent gets it when it starts."
	case r.Hosted.Goal.Version == 0:
		return "The agent has not confirmed a goal yet. If this stays, update the runner on its machine: older ones cannot pass a goal on."
	}
	return fmt.Sprintf("The agent gets version %d when its turn ends.", g.Version)
}

// goalSay is the change in a few words, for a screen reader.
func goalSay(r *model.Run) string {
	v := goalOf(r)
	if v == nil {
		return ""
	}
	return fmt.Sprintf("Goal version %d: %s", v.Wanted, v.Chip)
}
