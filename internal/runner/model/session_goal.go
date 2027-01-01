package model

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/pkg/errx"
)

// SessionGoal is what a hosted session should work toward: the newest version
// of its goal. What the agent really has is HostedState.Goal, folded from the
// session's own events, so the two can differ.
type SessionGoal struct {
	// Version grows by one each time Text changes. The runner and the agent
	// see only the newest one; versions in between are skipped.
	Version int64     `bson:"version"`
	Text    string    `bson:"text"`
	At      time.Time `bson:"at"`
	// Epoch is the lease the version was made under, 0 before the first lease.
	Epoch int64 `bson:"epoch,omitempty"`
	// TurnFor is the version an extra turn was started for, 0 for none. One
	// version gets at most one such turn, applied or not.
	TurnFor int64 `bson:"turnFor,omitempty"`
	// Turns counts those turns over all versions, at most MaxGoalTurns.
	Turns int `bson:"turns,omitempty"`
	// Refused is the version the session could not take, 0 for none.
	Refused int64 `bson:"refused,omitempty"`
}

// MaxGoalTurns bounds the extra turns of one session over all versions of its
// goal: an agent that edits its own task each time must not go on for ever.
const MaxGoalTurns = 5

// GoalPending: the agent does not have the newest goal yet.
func (r *Run) GoalPending() bool {
	return r.Goal != nil && r.Goal.Version > r.Hosted.Goal.Version
}

// TakesGoal: only a hosted Claude session can be given a goal; Codex cannot.
// The orchestrator and a review have theirs in what they are told first.
func (r *Run) TakesGoal() bool {
	return r.Mode == ModeAuto && PipelineOf(r) == SessionPipeline && r.Orchestrator == nil && r.CommitReview == nil
}

// MaxGoalRules bounds the owner's rules, so they always fit into a goal
// (agent.MaxGoalBytes) next to the task.
const MaxGoalRules = 3000

// ParseGoalRules reads the settings field with the owner's rules.
func ParseGoalRules(text string) (string, error) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	switch {
	case !utf8.ValidString(text) || strings.ContainsRune(text, 0):
		return "", errx.Validation("the session rules hold a character that is not text.")
	case len(text) > MaxGoalRules:
		// Letters mean something to a person, bytes do not.
		cut := MaxGoalRules
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		return "", errx.Validation(fmt.Sprintf("the session rules are too long: remove about %d characters.", utf8.RuneCountInString(text[cut:])))
	}
	return text, nil
}

// applyGoal folds what the agent says it has. Order comes from the caller.
func (s *HostedState) applyGoal(g *agent.GoalApplied) {
	if g != nil {
		s.Goal = *g
	}
}
