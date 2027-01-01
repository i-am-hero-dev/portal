package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// OrchestratorLane is the lane of a project's orchestrator run: it runs next to
// a run that works on the same task.
const OrchestratorLane = "orchestrator"

// Orchestration is what a run has to do with the orchestrator of its project.
type Orchestration struct {
	// Slot is a place that one live run of the tenant can have at a time: that
	// of the orchestrator, or one of its executors'. "" = the run needs none.
	Slot string `bson:"slot,omitempty" json:"-"`
	// Orchestrator is set on the orchestrator's own run. It works on no task:
	// TaskID is the goal it works towards.
	Orchestrator *OrchestratorJob `bson:"orchestrator,omitempty" json:"-"`
	// LostAt is since when the session waits for a person, because its agent
	// process stopped or its computer went away. See GiveUpAt.
	LostAt *time.Time `bson:"lostAt,omitempty" json:"-"`
	// LeasedAt is when a computer took the run; nil: before that was kept.
	LeasedAt *time.Time `bson:"leasedAt,omitempty" json:"-"`
	// RunningAt is when its runner reported it as running, shortly before the first message; nil: old.
	RunningAt *time.Time `bson:"runningAt,omitempty" json:"-"`
}

// LostAtField is Orchestration.LostAt in a stored run.
const LostAtField = "lostAt"

// LeasedAtField is Orchestration.LeasedAt in a stored run.
const LeasedAtField = "leasedAt"

// RunningAtField is Orchestration.RunningAt in a stored run.
const RunningAtField = "runningAt"

// OrchestratorJob is the project a run orchestrates.
type OrchestratorJob struct {
	ProjectID  bson.ObjectID `bson:"projectID"`
	ProjectKey string        `bson:"projectKey"`
	// Rules are the same for every run. They stand before anything of this run,
	// as the system prompt, so that the model reads them from its cache.
	Rules string `bson:"rules,omitempty"`
	// Prompt is the first message: the goal, the limits and what woke the run. In
	// a run from before Rules was kept, the rules are its beginning.
	Prompt string `bson:"prompt"`
	// TokenIDs are the tokens the run was given: what was done with one stays
	// known as its doing after the token itself is deleted.
	TokenIDs []string `bson:"tokenIDs,omitempty"`
	// OverdueAt is when its computer was first asked to end the agent: by a
	// person, or because the run was found live after OrchestratorTime. The run
	// is closed without its computer StopIgnoredAfter later.
	OverdueAt *time.Time `bson:"overdueAt,omitempty"`
	// TimedOut: iamhero stopped the run at that time, no person did. It failed,
	// and what it was started for goes to the next run.
	TimedOut bool `bson:"timedOut,omitempty"`
	// Silent: iamhero stopped it because its turn gave no sign of life, see silence.go.
	Silent bool `bson:"silent,omitempty"`
	// Tick is the last turn iamhero gave to the session. nil on a run from
	// before sessions stayed: its one turn ends it.
	Tick *Tick `bson:"tick,omitempty"`
	// FinishAt is when the session was asked to end because a new one takes over.
	FinishAt *time.Time `bson:"finishAt,omitempty"`
	// FinishWhy is why, stored by the same write, so that a lost answer does not lose it.
	FinishWhy string `bson:"finishWhy,omitempty"`
}

// OrchestratorTime is how long one turn of an orchestrator may take, the first
// one from the start of the run. While it goes on no other can start.
const OrchestratorTime = time.Hour

// OrchestratorCleanup is how long the run of an orchestrator whose agent has
// ended waits for a sign of its computer: it has no work to save, and while it
// is live no other can start.
const OrchestratorCleanup = 2 * time.Minute

// Fields of OrchestratorJob in a stored run.
const (
	OverdueAtField = "orchestrator.overdueAt"
	TimedOutField  = "orchestrator.timedOut"
	SilentField    = "orchestrator.silent"
)

// Why a run of an orchestrator that took too long is over.
const (
	OrchestratorTimedOut    = "Stopped by iamhero: its turn did not end within an hour"
	OrchestratorNotEnded    = "its turn did not end within an hour, and its computer did not end it in 5 minutes after that: the agent may still run there"
	OrchestratorStopIgnored = "Stopped by owner, but its computer did not end it in 5 minutes: the agent may still run there"
)

// Overdue reports whether the agent of an orchestrator run works for longer than
// it may, or does not take what it is told. One that waits for its next tick, or for
// the reset of a usage limit, is not.
func (r *Run) Overdue(now time.Time) bool {
	if r.Orchestrator == nil || r.State != RunPreparing && r.State != RunRunning || r.WaitsForLimit() {
		return false
	}
	job, since := r.Orchestrator, r.CreatedAt
	if job.FinishAt != nil {
		return now.Sub(*job.FinishAt) >= TickWait
	}
	if t := job.Tick; t != nil && t.ID != r.ID {
		if t.TakenAt == nil && t.EndedAt == nil && now.Sub(t.Since()) >= TickWait {
			return true
		}
		since = t.Since()
	}
	return !r.WaitsForTick() && now.Sub(r.afterLimit(since)) >= OrchestratorTime
}

// FailedByTime reports whether iamhero stopped the run before its turn ended.
func (r *Run) FailedByTime() bool {
	return r.Orchestrator != nil && r.Orchestrator.TimedOut && (r.ExitCode == nil || *r.ExitCode != 0)
}
