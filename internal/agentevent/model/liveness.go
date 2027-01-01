package model

import (
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// Liveness windows. They are the owner's rules for "is an agent working on
// this task right now": hooks fire on every tool call, so a working session
// is never silent for long, while a person reading a diff for ten minutes
// still counts as active.
const (
	// ActiveWindow: a last event younger than this means the agent works.
	ActiveWindow = 15 * time.Minute
	// PausedWindow: between ActiveWindow and this the agent is paused (it
	// probably waits for the person); older means nobody works on the task.
	PausedWindow = 60 * time.Minute
)

// LivenessState is how alive the agents bound to a task look.
type LivenessState string

// The three states. A task that never had a bound session has no Liveness
// at all (the views render nothing), so there is no "unknown" state.
const (
	LivenessActive LivenessState = "active" // last event < 15 min ago, not stopped
	LivenessPaused LivenessState = "paused" // last event 15-60 min ago, or the turn ended (Stop) < 60 min ago
	LivenessIdle   LivenessState = "idle"   // last event > 60 min ago
)

// rank orders states so that the liveliest of several sessions wins.
func (s LivenessState) rank() int {
	switch s {
	case LivenessActive:
		return 2
	case LivenessPaused:
		return 1
	}
	return 0
}

// Liveness is the derived "is anybody working on this task" state of one
// task. It is computed on read from agent_sessions and never stored.
type Liveness struct {
	State LivenessState
	// LastEventAt, LastTool and Machine describe the most recent session
	// among those in State (so "active 2 min ago" names the active session,
	// not a stopped one that happened to end later).
	LastEventAt time.Time
	// LastTool is the tool name as the hook reported it, e.g.
	// "mcp__iamhero__claim_task". It is agent-written: escape it on output.
	LastTool string
	Machine  string
	// Name is that session's display name (owner title or Claude Code's
	// name); agent-written, escape it on output.
	Name string
	// Sessions counts every session currently bound to the task.
	Sessions int
	// NoChannel is true when the session described above has no live
	// channel: it cannot receive the owner's comments or messages until it
	// is restarted with the channel.
	NoChannel bool
	// Problem is the runner's reason when that session is open but cannot be
	// reached (see Session.Undeliverable).
	Problem string
}

// SessionState classifies one session at now.
//
// Claude Code sends Stop at the end of every assistant turn, not when the
// session closes (that is SessionEnd, which also unbinds the session, so it
// no longer counts at all). So a Stop (endedAt set) means "the agent
// finished its turn and waits for the person": paused, not idle, until the
// usual 60-minute silence makes it idle. Any later event clears
// endedAt and the session is active again, except a Notification, the end of
// a subagent and a compaction, which are no work of the session itself. A closed
// session (SessionEnd) is idle at once, wherever it is still listed (the
// task's Sessions tab keeps past sessions).
func SessionState(s *Session, now time.Time) LivenessState {
	age := now.Sub(s.LastEventAt)
	if s.Closed {
		return LivenessIdle // SessionEnd: nobody is working any more
	}
	if s.EndedAt != nil {
		if age < PausedWindow {
			return LivenessPaused
		}
		return LivenessIdle
	}
	switch {
	case age < ActiveWindow:
		return LivenessActive
	case age < PausedWindow:
		return LivenessPaused
	}
	return LivenessIdle
}

// ComputeLiveness folds the sessions bound to one task into a Liveness.
// It returns false when there are none (nothing to render).
func ComputeLiveness(sessions []Session, now time.Time) (Liveness, bool) {
	if len(sessions) == 0 {
		return Liveness{}, false
	}
	var best *Session
	bestState := LivenessIdle
	for i := range sessions {
		s := &sessions[i]
		st := SessionState(s, now)
		// Better state wins; within the same state the newest event wins.
		if best == nil || st.rank() > bestState.rank() ||
			(st.rank() == bestState.rank() && s.LastEventAt.After(best.LastEventAt)) {
			best, bestState = s, st
		}
	}
	problem := ""
	if !best.Hidden {
		problem = best.Undeliverable(now)
	}
	return Liveness{
		State: bestState, LastEventAt: best.LastEventAt,
		LastTool: best.LastTool, Machine: best.Machine, Name: best.DisplayName(), Sessions: len(sessions),
		NoChannel: !best.Hidden && !best.HasLiveChannel(now), Problem: problem,
	}, true
}

// ShortTool turns "mcp__iamhero__claim_task" into "claim_task": the server
// prefix only repeats which MCP server the call went to.
func ShortTool(tool string) string {
	if strings.HasPrefix(tool, "mcp__") {
		if i := strings.LastIndex(tool, "__"); i > len("mcp__")-1 {
			return tool[i+2:]
		}
	}
	return tool
}

// LivenessMap maps a task ID to its Liveness; tasks without a bound
// session are absent.
type LivenessMap map[bson.ObjectID]Liveness
