package model

import (
	"strings"
	"time"
)

// Watchdog limits. The estimate comes from hook activity alone, so the
// owner can tune how long a silent session is left alone per project.
const (
	// DefaultStuckAfter is how long a session holding a task may stay
	// silent before it is estimated to be stuck.
	DefaultStuckAfter = 15 * time.Minute
	// MinStuckMinutes and MaxStuckMinutes bound the per-project setting: a
	// shorter limit would flag every long build or test run, a longer one
	// would never fire before the claim lease runs out.
	MinStuckMinutes = 5
	MaxStuckMinutes = 240
)

// Estimate is what the owner is told a session is doing. It is derived from
// hook events only: there is no process proof and no turn proof, so every
// label says it is an estimate.
type Estimate string

// The estimates. They are kept apart on purpose: "waiting for you" and
// "idle" must never read as a fault.
const (
	EstimateActive  Estimate = "active"
	EstimateWaiting Estimate = "waiting"
	EstimateIdle    Estimate = "idle"
	EstimateOffline Estimate = "offline"
	EstimateStuck   Estimate = "stuck"
)

// Label is the text shown for the estimate; none of them claims certainty.
func (e Estimate) Label() string {
	switch e {
	case EstimateActive:
		return "active (estimated)"
	case EstimateWaiting:
		return "waiting for you (estimated)"
	case EstimateOffline:
		return "offline (estimated)"
	case EstimateStuck:
		return "probably stuck"
	}
	return "idle (estimated)"
}

// Short is the estimate in a count ("2 probably stuck"), without the word
// "estimated": the count's own line says they are estimates.
func (e Estimate) Short() string {
	switch e {
	case EstimateActive:
		return "active"
	case EstimateWaiting:
		return "waiting for you"
	case EstimateOffline:
		return "offline"
	case EstimateStuck:
		return "probably stuck"
	}
	return "idle"
}

// StuckAfterFor turns a project's setting (minutes, 0 = default) into the
// silence limit; a value outside the bounds falls back to the default.
func StuckAfterFor(minutes int) time.Duration {
	if minutes < MinStuckMinutes || minutes > MaxStuckMinutes {
		return DefaultStuckAfter
	}
	return time.Duration(minutes) * time.Minute
}

// ProjectKeyOf is the project part of a task key ("HERO-12" is "HERO").
func ProjectKeyOf(taskKey string) string {
	if i := strings.LastIndex(taskKey, "-"); i > 0 {
		return taskKey[:i]
	}
	return ""
}

// AsksOwner reports whether the newest event is a Notification hook
// (a permission prompt or an idle prompt): the agent is calling for the
// person. The next event of any other kind (the person answered, the agent
// went on) replaces LastHook and ends the waiting. A question put through
// ask_owner is not read from hook events at all: the hook can be throttled
// or the call can fail, so the question stored on the task decides (see the
// sessions service).
func (s *Session) AsksOwner() bool { return s.LastHook == HookNotification }

// EstimateOf classifies one session at now. stuckAfter is the project's
// silence limit for the held task.
//
//   - offline: SessionEnd was seen;
//   - idle: the turn ended (Stop), or nothing is held and nothing happens;
//   - waiting: the last event is a question or a notification, however
//     long ago (the owner is the one who is late, not the agent);
//   - stuck: a task is held, the turn is open and no event arrived for
//     stuckAfter;
//   - active: events keep arriving.
func EstimateOf(s *Session, now time.Time, stuckAfter time.Duration) Estimate {
	age := now.Sub(s.LastEventAt)
	switch {
	case s.Closed:
		return EstimateOffline
	case s.EndedAt != nil:
		return EstimateIdle
	case s.AsksOwner():
		return EstimateWaiting
	case !s.Bound():
		if age < ActiveWindow {
			return EstimateActive
		}
		return EstimateIdle
	case age < stuckAfter:
		return EstimateActive
	}
	return EstimateStuck
}
