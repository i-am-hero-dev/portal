package model

import (
	"sort"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

// Transcript limits. The hook script applies the same caps; they are
// repeated here because the server never trusts the client.
const (
	// MaxTurns is how many turns one transcript keeps (the newest win).
	MaxTurns = 4000
	// MaxTurnText caps the text of a prompt or an answer.
	MaxTurnText = 16 << 10
	// MaxToolInput caps the JSON of a tool call's parameters.
	MaxToolInput = 8 << 10
	// MaxTranscriptBytes caps the DECOMPRESSED request body. It also keeps
	// the stored document far below MongoDB's 16 MB limit.
	MaxTranscriptBytes = 8 << 20
	// maxToolName and maxPathField bound short strings.
	maxToolName = 128
)

// Turn roles.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	RoleTool      = "tool"
)

// Turn is one step of a session: a prompt of the person, a text answer of
// the agent or one tool call. Tool OUTPUT is never stored (it is large and
// may hold secrets). Text, Tool and Input are agent- or person-written:
// render them escaped or as sanitized markdown only.
type Turn struct {
	At   time.Time `bson:"at" json:"at"`
	Role string    `bson:"role" json:"role"`
	// Text is the prompt or the answer (empty for tool turns).
	Text string `bson:"text,omitempty" json:"text,omitempty"`
	// Tool and Input are set for tool turns: the tool name as Claude Code
	// reports it ("Bash", "mcp__iamhero__claim_task") and its redacted
	// parameters as one JSON string.
	Tool  string `bson:"tool,omitempty" json:"tool,omitempty"`
	Input string `bson:"input,omitempty" json:"input,omitempty"`
	// Sidechain marks turns of a subagent, not of the main conversation.
	Sidechain bool `bson:"sidechain,omitempty" json:"sidechain,omitempty"`
	// Error is true when the tool call failed.
	Error bool `bson:"error,omitempty" json:"error,omitempty"`
}

// Transcript is the stored record of one session, upserted by sessionID.
type Transcript struct {
	ID        bson.ObjectID `bson:"_id,omitempty"`
	TenantID  string        `bson:"tenantID"`
	OwnerID   string        `bson:"ownerID,omitempty"` // as Session.OwnerID
	SessionID string        `bson:"sessionID"`
	Machine   string        `bson:"machine,omitempty"`
	Cwd       string        `bson:"cwd,omitempty"`
	GitRemote string        `bson:"gitRemote,omitempty"`
	GitBranch string        `bson:"gitBranch,omitempty"`
	StartedAt time.Time     `bson:"startedAt"`
	// LastAt is the time of the newest turn.
	LastAt time.Time `bson:"lastAt"`
	// Turns is the conversation, oldest first. Lists load the document
	// without it (storage projection); pages read slices of it.
	Turns []Turn `bson:"turns,omitempty"`
	// TurnTimes is At of every turn, so a task's share of the session can
	// be counted and paged without loading the turns.
	TurnTimes []time.Time `bson:"turnTimes"`
	// Dropped counts turns the hook cut from the start of a long session.
	Dropped int `bson:"dropped,omitempty"`
	// Usage is one entry per model answer of the whole session (the hook
	// never cuts it with the turns). Lists and sums read it without turns.
	Usage []UsageEntry `bson:"usage,omitempty"`
	// UsageKnown is false for a transcript sent by a hook that sends no
	// usage; its tokens are unknown, not zero.
	UsageKnown bool `bson:"usageKnown,omitempty"`
	// UsageFrom is set when older answers were cut (by the hook or the
	// hub's cap): usage before it is not complete. Nil: complete from the
	// start of the session.
	UsageFrom *time.Time `bson:"usageFrom,omitempty"`
	// UsageThrough is LastAt of the newest upload that carried usage. An
	// older hook can upload the same session later without usage: the work
	// after UsageThrough is then not measured.
	UsageThrough *time.Time        `bson:"usageThrough,omitempty"`
	UpdatedAt    time.Time         `bson:"updatedAt"`
	Source       *TranscriptCursor `bson:"source,omitempty"`
	// ExpireAt drives the TTL index: LastAt + RawRetention for a session
	// no task ever claimed. Nil once the session is linked to a task, so
	// the transcript is kept (a missing field is never expired).
	ExpireAt *time.Time `bson:"expireAt,omitempty"`
}

// TranscriptInput is the JSON body of POST /api/v1/agent-sessions/transcript,
// built by the `iamhero hook` command (internal/hookcli).
type TranscriptInput struct {
	SessionID string      `json:"session_id"`
	Event     string      `json:"event,omitempty"` // Stop or SubagentStop
	Cwd       string      `json:"cwd,omitempty"`
	GitRemote string      `json:"git_remote,omitempty"`
	GitBranch string      `json:"git_branch,omitempty"`
	Dropped   int         `json:"dropped_turns,omitempty"`
	Turns     []TurnInput `json:"turns"`
	// UsageOnly: the sender knows what the session used but does not send
	// the conversation (the runner, for Codex threads). Turns are ignored.
	UsageOnly bool `json:"usage_only,omitempty"`
	// Usage is nil when the hook is older than usage reporting (the field
	// is missing); an empty list means a session with no model answer yet.
	Usage *[]UsageInput `json:"usage,omitempty"`
	// UsageDropped counts the oldest answers the hook left out of Usage
	// (its cap): usage before the first entry is then not complete. Nil:
	// a hook from before the field, which may have cut at the same cap
	// without saying so (see usageCut).
	UsageDropped *int `json:"usage_dropped,omitempty"`
}

// TurnInput is one turn as the hook sends it; At is an RFC 3339 string
// because that is what Claude Code writes in its transcript.
type TurnInput struct {
	At        string `json:"at"`
	Role      string `json:"role"`
	Text      string `json:"text,omitempty"`
	Tool      string `json:"tool,omitempty"`
	Input     string `json:"input,omitempty"`
	Sidechain bool   `json:"sidechain,omitempty"`
	Error     bool   `json:"error,omitempty"`
}

// NewTranscript validates in and turns it into the stored form: unknown
// roles and empty turns are dropped, every field is redacted and capped,
// turns are ordered by time and cut to the newest MaxTurns. now stands in
// for a missing or unparsable turn time.
func NewTranscript(in *TranscriptInput, machine string, now time.Time) (*Transcript, error) {
	if err := checkSessionID(in.SessionID); err != nil {
		return nil, err
	}
	if in.UsageOnly {
		return usageOnlyTranscript(in, machine, now)
	}
	turns := make([]Turn, 0, len(in.Turns))
	last := now
	for i := range in.Turns {
		t, ok := cleanTurn(&in.Turns[i], last)
		if !ok {
			continue
		}
		last = t.At
		turns = append(turns, t)
	}
	if len(turns) == 0 {
		return nil, errx.Validation("transcript has no turns")
	}
	// The hook sorts already; sorting again keeps the time-index lookups of
	// the readers correct for any client. Stable: equal times keep order.
	sort.SliceStable(turns, func(i, j int) bool { return turns[i].At.Before(turns[j].At) })
	dropped := max(in.Dropped, 0)
	if len(turns) > MaxTurns {
		dropped += len(turns) - MaxTurns
		turns = turns[len(turns)-MaxTurns:]
	}
	var (
		usage        []UsageEntry
		usageFrom    *time.Time
		usageThrough *time.Time
	)
	if in.Usage != nil {
		var cut int
		usage, cut = CleanUsage(*in.Usage)
		if usageCut(in.UsageDropped, len(*in.Usage), cut) && len(usage) > 0 {
			usageFrom = &usage[0].At
		}
	}
	times := make([]time.Time, len(turns))
	for i := range turns {
		times[i] = turns[i].At
	}
	if in.Usage != nil {
		usageThrough = &times[len(times)-1]
	}
	return &Transcript{
		UsageFrom: usageFrom, UsageThrough: usageThrough,
		SessionID: in.SessionID, Machine: Truncate(machine, MaxMachineLen),
		Cwd: Truncate(in.Cwd, maxFieldLen), GitRemote: Truncate(Redact(in.GitRemote), maxFieldLen),
		GitBranch: Truncate(in.GitBranch, maxFieldLen),
		StartedAt: times[0], LastAt: times[len(times)-1],
		Turns: turns, TurnTimes: times, Dropped: dropped, UpdatedAt: now,
		Usage: usage, UsageKnown: in.Usage != nil,
	}, nil
}

// cleanTurn validates one input turn. fallback is the time of the previous
// turn, used when the turn has no usable time.
func cleanTurn(in *TurnInput, fallback time.Time) (Turn, bool) {
	t := Turn{Role: in.Role, Sidechain: in.Sidechain, Error: in.Error}
	switch in.Role {
	case RoleUser, RoleAssistant:
		t.Text = CleanField(in.Text, MaxTurnText)
		if strings.TrimSpace(t.Text) == "" {
			return Turn{}, false
		}
	case RoleTool:
		t.Tool = Truncate(in.Tool, maxToolName)
		if t.Tool == "" {
			return Turn{}, false
		}
		t.Input = CleanInput(in.Input, MaxToolInput)
	default:
		return Turn{}, false
	}
	at, err := time.Parse(time.RFC3339, in.At)
	if err != nil {
		at = fallback
	}
	t.At = at.UTC()
	return t, true
}
