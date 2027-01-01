package model

import "github.com/i-am-hero-dev/agents/agent"

// SessionEvent stores the redacted wire representation. Payload can be
// truncated text, so readers must check Truncated before decoding JSON.
type SessionEvent struct {
	Kind    string `bson:"kind,omitempty"`
	Request string `bson:"request,omitempty"`
	// Tool is the masked name of the tool of a request whose payload was cut.
	Tool string `bson:"tool,omitempty"`
	// Cost is the price of the turn a turn_end event closes, in USD. It is
	// kept beside the payload, which may be cut.
	Cost float64 `bson:"cost,omitempty"`
	// Model answered the turn a turn_end event closes.
	Model string `bson:"model,omitempty"`
	// Used is what the runner read about that turn; nil = nothing.
	Used      *TurnUsage `bson:"used,omitempty"`
	Key       string     `bson:"key"`
	Seq       int64      `bson:"seq"`
	Payload   string     `bson:"payload"`
	Truncated bool       `bson:"truncated,omitempty"`
	Steer     bool       `bson:"steer,omitempty"`
	// Skipped: the pieces of the message right before this one were not read.
	Skipped bool `bson:"-"`
	// Goal is set on a goal event: the version the agent has now.
	Goal *agent.GoalApplied `bson:"goal,omitempty"`
}

// TurnUsage is the token use of one turn, see proto.SessionBatch.
type TurnUsage struct {
	Models      []StepModel `bson:"models,omitempty"`
	CostPartial bool        `bson:"costPartial,omitempty"`
}

// Quiet is a provider message without a meaning of its own; only its kind is
// known. It takes no line on the page, unless its payload holds an error.
func (e *SessionEvent) Quiet() bool { return e.Kind == string(agent.EventOther) }

// Piece is a part of a message: Codex sends its text word by word. Pieces in a
// row are one message; whatever stands between two of them ends it.
func (e *SessionEvent) Piece(r *Run) bool {
	return e.Kind == string(agent.EventText) && !e.Truncated && PipelineOf(r) == CodexPipeline
}

// SessionRange describes host positions before duplicate sources are removed.
type SessionRange struct {
	First, Last int64
	Positions   []int64
}

// SessionPage is a bounded window at Cursor. More requests the next page.
type SessionPage struct {
	Rows    []SessionEvent
	Cursor  int64
	More    bool
	Start   int64
	Expired bool
	Missing map[int64][]MissingEvents
	// Cut: reading stopped at its bound, so the oldest message may lack its
	// beginning.
	Cut bool
}

// MissingEvents is a range of host positions between two retained rows.
type MissingEvents struct{ First, Last int64 }
