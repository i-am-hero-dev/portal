package model

import (
	"cmp"
	"strings"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
)

// OrchestratorSilence is how long the turn of an orchestrator may give no sign of life.
// The heartbeats of its computer are none: they go on beside an agent that hangs.
const OrchestratorSilence = 10 * time.Minute

// Why a run whose turn gave no sign of life is over.
const (
	OrchestratorSilent         = "Stopped by iamhero: no sign of life for 10 min"
	OrchestratorSilentNotEnded = "no sign of life for 10 min, and its computer did not end it in 5 minutes after that: the agent may still run there"
)

// Fields of the signs of life in a stored run.
const (
	ActedAtField = "hosted.actedAt"
	WatchedField = TickField + ".watched"
)

// SignsOfLife are the events of a session that say that its agent works.
func SignsOfLife() []string {
	return []string{string(agent.EventText), string(agent.EventToolUse), string(agent.EventToolResult)}
}

// act notes a sign of life. received has whole seconds, cut off, so the next one is taken:
// silence is never counted from before the event.
func (s *HostedState) act(received time.Time) {
	if at := received.Add(time.Second); s.ActedAt == nil || at.After(*s.ActedAt) {
		s.ActedAt = &at
	}
}

// Silent reports whether the turn that the session works on gave no sign of life for
// OrchestratorSilence.
func (r *Run) Silent(now time.Time) bool {
	since, works := r.silentSince()
	return works && now.Sub(since) >= OrchestratorSilence
}

// silentSince is the last sign of life of the turn, or its start. works is false while no
// turn goes on: the run is preparing, idle or ending, or waits for a place or a usage limit.
func (r *Run) silentSince() (since time.Time, works bool) {
	job := r.Orchestrator
	if job == nil || r.State != RunRunning || r.WaitsForLimit() || job.FinishAt != nil {
		return since, false
	}
	t := job.Tick
	switch {
	case t == nil || !t.Watched || t.EndedAt != nil:
		return since, false
	case t.TakenAt != nil:
		since = *t.TakenAt
	case t.ID == r.ID && t.LostAt != nil: // the first message will not come any more
		since = *t.LostAt
	case t.ID == r.ID && r.Hosted.ActedAt != nil: // the first turn, its receipt lost
		since = *r.Hosted.ActedAt
	default: // still on its way: the hour limits the first message, TickWait a later one
		return since, false
	}
	for _, at := range []*time.Time{r.RunningAt, r.Hosted.ActedAt} { // no clock starts before the session did
		if at != nil && at.After(since) {
			since = *at
		}
	}
	return r.afterLimit(since), true
}

// WhyClosed says why a run that was asked to stop has to end without its computer, ""
// while that still has time.
func (r *Run) WhyClosed(now time.Time) string {
	job := r.Orchestrator
	if job == nil || job.OverdueAt == nil || now.Sub(*job.OverdueAt) < StopIgnoredAfter {
		return ""
	}
	switch {
	case r.State == RunExited && job.Silent && r.FailedByTime():
		why := cmp.Or(r.Reason, OrchestratorSilent)
		if !strings.Contains(why, OrchestratorSilent) { // a report read before the stop
			why = OrchestratorSilent + "; " + why
		}
		return why + "; the runner did not report cleanup within 5 minutes"
	case r.State != RunPreparing && r.State != RunRunning:
		return ""
	case !job.TimedOut:
		return OrchestratorStopIgnored
	case job.Silent:
		return OrchestratorSilentNotEnded
	}
	return OrchestratorNotEnded
}
