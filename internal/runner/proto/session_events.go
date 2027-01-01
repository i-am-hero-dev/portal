package proto

import (
	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/model"
)

// A run hosts one session. The URL supplies its stable identity across restarts.
const (
	PathSessionEventsFmt = "/api/runner/v1/runs/%s/events"
	MaxSessionEvents     = 128
	MaxSessionBatchBytes = 256 << 10
	MaxSessionEventBytes = 32 << 10
)

// SessionBatch ends at the host log sequence, independent of keeper rotations.
type SessionBatch struct {
	Events  []agent.Event `json:"events"`
	LastSeq int64         `json:"lastSeq"`
	// Usage is the token use of the turn that the last event closes, per model
	// with its price. Only a runner that reads it itself sends it (Codex).
	Usage []model.StepModel `json:"usage,omitempty"`
	// CostPartial: the price of that turn leaves something out, a model
	// without a price or a request that was cut off.
	CostPartial bool `json:"costPartial,omitempty"`
}

// SessionAck permits Host.Commit through the confirmed host sequence.
type SessionAck struct {
	Confirmed int64 `json:"confirmed" bson:"confirmed"`
}
