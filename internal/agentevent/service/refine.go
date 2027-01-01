package service

import (
	"strings"
	"time"

	"iamhero.dev/internal/agentevent/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// refine corrects a hook-only estimate with what is stored elsewhere. hold is
// nil and runnerSeen zero when that source was not read.
//
//   - A session with an open question to the owner is waiting for them, in
//     any turn state: the question is stored on the task, so it counts even
//     when its hook event was throttled away or the turn then ended, and a
//     failed ask_owner (no question stored) never counts.
//   - A session "probably stuck" that no longer holds the task's claim (it
//     expired, another session took the task, or the task was deleted) holds
//     nothing: idle.
//   - A session that looks active or stuck, whose machine's runner and the
//     session itself have both been silent for MachineGoneAfter, is offline.
func refine(e model.Estimate, s *model.Session, hold *taskmodel.Hold, runnerSeen, now time.Time) model.Estimate {
	if s.Closed {
		return e
	}
	if hold != nil && hold.Asks(s.SessionID, s.Holds(hold.ClaimActor)) {
		return model.EstimateWaiting
	}
	if e == model.EstimateStuck && hold != nil && !s.Holds(hold.ClaimActor) {
		return model.EstimateIdle
	}
	if (e == model.EstimateStuck || e == model.EstimateActive) && model.MachineGone(runnerSeen, s.LastEventAt, now) {
		return model.EstimateOffline
	}
	return e
}

// machineKey is the lower-case label the runner side uses for a session's machine.
func machineKey(s *model.Session) string { return strings.ToLower(strings.TrimSpace(s.Machine)) }
