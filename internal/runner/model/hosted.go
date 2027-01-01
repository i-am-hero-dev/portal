package model

import (
	"path"
	"slices"
	"time"

	"github.com/i-am-hero-dev/agents/agent"
)

// HostedState is folded from published, deduplicated rows alongside slot clearance.
type HostedState struct {
	Started      time.Time `bson:"started,omitempty"`
	Seq          int64     `bson:"seq"`
	Episode      int64     `bson:"episode,omitempty"`
	Pending      []string  `bson:"pending,omitempty"`
	Intervention bool      `bson:"intervention,omitempty"`
	// Kept: the session ended and its machine kept the conversation and the
	// folder, so the owner can take it over there.
	Kept bool `bson:"kept,omitempty"`
	// CostUSD sums the prices of the finished turns; 0 = none reported. The
	// events expire, this stays.
	CostUSD float64 `bson:"costUSD,omitempty"`
	// CostWhole: CostUSD has every turn, from the first event on. False for a
	// session that began before the hub summed prices, and once a turn ended
	// without a price: CostUSD is then a lower bound.
	CostWhole bool `bson:"costWhole,omitempty"`
	// CostHours is CostUSD by the hour each turn ended; CostAt is when the
	// last price came in. A turn priced before the hub kept hours is missing.
	CostHours []HourCost `bson:"costHours,omitempty"`
	CostAt    *time.Time `bson:"costAt,omitempty"`
	// Models are the models of the finished turns, each once.
	Models []string `bson:"models,omitempty"`
	// Usage is the token use per model, for an agent whose runner reads it
	// (Codex). Empty: not known.
	Usage []StepModel `bson:"usage,omitempty"`
	// TurnOpen: a turn was accepted and has not ended.
	TurnOpen bool `bson:"turnOpen,omitempty"`
	// Marks count its tool calls and turns by event.ActivitySlot, the oldest
	// first, no longer than the activity strip.
	Marks []HostedMark `bson:"marks,omitempty"`
	// Goal is the goal version the agent has, and how it got it.
	Goal agent.GoalApplied `bson:"goal,omitempty"`
	// ActedAt is when the last output or tool call came in, see SignsOfLife.
	ActedAt *time.Time `bson:"actedAt,omitempty"`
}

// KeptField is HostedState.Kept in a stored run.
const KeptField = "hosted.kept"

// CanHandOff: a Claude session the runner hosts. What can be continued by hand
// is its conversation and the folder it worked in. One that worked in a given
// folder (Start) keeps neither: its machine has no herdr to open them in. An
// orchestrator and a review have nothing to go on with: the next run starts anew.
func (r *Run) CanHandOff() bool {
	return !r.InFolder() && r.Orchestrator == nil && r.CommitReview == nil && r.KeeperSession && r.Mode == ModeAuto && PipelineOf(r) == SessionPipeline && r.SessionID != ""
}

// OpensHandOff: a hands-on run that opens a hosted session in herdr. Only
// those name their person (TakeOverBy) or have no repository.
func (r *Run) OpensHandOff() bool {
	return r.TakeOver && r.Mode == ModeHandsOn && (len(r.Repos) == 0 || r.TakeOverBy != "")
}

// WorkedInCopy: the hosted session worked in a copy of its repos. A runner
// from before that gave it the scratch folder runs/<run>, whatever repos the
// run names.
func (r *Run) WorkedInCopy() bool {
	return r.CanHandOff() && len(r.Repos) > 0 && r.Folder != "" && path.Base(r.Folder) != r.ID.Hex()
}

// Apply keeps the first stall sequence until progress or turn completion.
func (s *HostedState) Apply(row SessionEvent, received time.Time) {
	if row.Seq <= s.Seq {
		return
	}
	if s.Seq == 0 {
		s.CostWhole = true
	}
	s.Seq = row.Seq
	s.mark(row.Kind, received)
	// A session that ended without closing its turn has used tokens as well.
	// Counted once: after the end of a turn with a price or tokens the exit adds nothing.
	lost := row.Kind == string(agent.EventExited) && row.Used != nil && (s.TurnOpen || len(s.Usage) == 0 && s.CostUSD == 0)
	if row.Kind == string(agent.EventTurnEnd) || lost {
		s.addTurn(&row, received)
	}
	switch agent.EventKind(row.Kind) {
	case agent.EventAccepted:
		if !row.Steer {
			s.TurnOpen = true
			s.Pending = nil
			s.Intervention = false
		}
		s.Episode = 0
	case agent.EventText, agent.EventToolUse, agent.EventToolResult:
		s.Episode = 0
		s.act(received)
	case agent.EventApproval:
		if !slices.Contains(s.Pending, row.Request) {
			s.Pending = append(s.Pending, row.Request)
		}
	case agent.EventApprovalDone:
		if i := slices.Index(s.Pending, row.Request); i >= 0 {
			s.Pending = slices.Delete(s.Pending, i, i+1)
		}
	case agent.EventIntervention, "failed":
		s.Intervention = true
	case agent.EventRecovered:
		s.Intervention = false
	case agent.EventGoal:
		s.applyGoal(row.Goal)
	case agent.EventStalled:
		if s.Episode == 0 && len(s.Pending) == 0 && !s.Intervention {
			s.Started = received
			s.Episode = row.Seq
		}
	case agent.EventTurnEnd, agent.EventStopped, agent.EventExited:
		// The exit follows a stop. A turn that ended without its tokens, at a usage limit,
		// is open too: the next turn or the exit brings them.
		untold := row.Kind == string(agent.EventTurnEnd) && row.Used == nil && row.Cost == 0
		s.TurnOpen = s.TurnOpen && (untold || row.Kind == string(agent.EventStopped))
		s.Pending = nil
		s.Episode = 0
	}
}

// HostedStuck requires the host’s own progress signal.
const HostedStuck = "stuck"

// HostedLabel separates process evidence from the runner's heartbeat.
func (r *Run) HostedLabel(offline bool) string {
	switch {
	case r.State == RunFailed:
		return "needs you"
	case r.State == RunExited || !IsLive(r.State):
		return ""
	case offline || r.State == RunOffline:
		return RunOffline
	case r.Hosted.Intervention:
		return "needs you"
	case len(r.Hosted.Pending) > 0 || r.State == RunWaiting:
		return "waiting for you"
	case r.Hosted.Episode > 0 && !r.CancelRequested:
		return HostedStuck
	}
	return ""
}

// maxHostedModels and maxModelName bound what a runner can put on a run.
const (
	maxHostedModels = 20
	maxModelName    = 100
)

func (s *HostedState) addModel(m string) {
	if m != "" && len(m) <= maxModelName && len(s.Models) < maxHostedModels && !slices.Contains(s.Models, m) {
		s.Models = append(s.Models, m)
	}
}

func (s *HostedState) addTurn(row *SessionEvent, received time.Time) {
	s.addCost(row.Cost, received)
	s.addModel(row.Model)
	if row.Used == nil {
		return
	}
	if row.Used.CostPartial {
		s.CostWhole = false
	}
	if all := AddModels(s.Usage, row.Used.Models); len(all) <= maxHostedModels {
		s.Usage = all
	}
}

// addCost counts the price of a finished turn; one that is missing or cannot
// be true leaves the sum a lower bound.
func (s *HostedState) addCost(usd float64, received time.Time) {
	if usd > 0 && usd <= maxStepCostUSD {
		s.CostUSD += usd
		s.CostHours = addHour(s.CostHours, HourCost{Hour: received, USD: usd})
		s.CostAt = &received
		return
	}
	s.CostWhole = false
}

// CostStored moves CostAt of a price that came in at received to the moment it
// is stored. A batch may wait in between, and the hourly sum looks for prices
// by this time.
func (s *HostedState) CostStored(received, now time.Time) {
	if s.CostAt != nil && s.CostAt.Equal(received) {
		s.CostAt = &now
	}
}
