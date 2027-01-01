package proto

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

const PathSessionCommandsFmt = "/api/runner/v1/runs/%s/commands"

// PathRelaunchFmt: POST → the run as it was leased, with new credentials, so
// the runner can start the agent of a lost session again. Only while a person's
// retry of that session is being carried out.
const PathRelaunchFmt = "/api/runner/v1/runs/%s/relaunch"

const (
	CommandPeek    = "peek"
	CommandOpen    = "open"
	CommandEnqueue = "enqueue"
	CommandNext    = "next"
	CommandReceipt = "receipt"
	CommandCancel  = "cancel"
	CommandStatus  = "status"
	CommandClose   = "close"
	// CommandResume confirms a retry: the session runs again under Keeper and
	// takes commands.
	CommandResume = "resume"
	// CommandStart asks, right before the message of a goal turn is sent,
	// whether the turn may still start. A take-over or a stop that was stored
	// after the turn was allowed wins; one stored later waits for the turn.
	CommandStart = "start"
	// CommandIdle says that a turn of a session that stays (Run.Stay) ended well
	// and the agent waits for a message. Seq is the event that closed the turn,
	// Text the end of the agent's answer, Read what the agent took into it.
	CommandIdle = "idle"
	// CommandPending returns the message that CommandNext would, and sends nothing: a
	// waiting session needs a place on its machine before it takes one. A delivered
	// message comes only when none stands behind it.
	// Full says that there was none, so the message is not late yet.
	CommandPending = "pending"

	CommandQueued    = "queued"
	CommandSending   = "sending"
	CommandDelivered = "delivered"
	CommandExecuted  = "executed"
	CommandExpired   = "expired"
	CommandCancelled = "cancelled"
	CommandFailed    = "failed"
	CommandUncertain = "uncertain"
	CommandInterrupt = "interrupt"
	CommandSteer     = "steer"
	// CommandRetry continues a session that lost its agent. Only the hub adds
	// it, for a person.
	CommandRetry = "retry"
	// CommandGoal hands the session the newest version of its goal. It starts
	// no turn and may be repeated: a version is set once.
	CommandGoal = "goal"
	// CommandGoalTurn is the one more turn a session gets when its goal
	// changed too late for the turn that just ended. Text is the message.
	CommandGoalTurn = "goal_turn"
	// CommandTick is the next turn of a session that stays. Only the hub adds it,
	// and only while the session is idle.
	CommandTick = "tick"
	// CommandFinish ends a session that stays, as after the turn of any other.
	CommandFinish = "finish"
)

// SessionGoal is one version of what a hosted session works toward.
type SessionGoal struct {
	Version int64  `json:"version" bson:"version"`
	Text    string `json:"text" bson:"text"`
}

// CommandRequest uses the run lease header and paired runner identity.
// Enqueue retries must reuse the caller's ID and absolute deadline.
type CommandRequest struct {
	Op      string    `json:"op"`
	Session string    `json:"session"`
	Keeper  string    `json:"keeper,omitempty"`
	ID      string    `json:"id,omitempty"`
	Kind    string    `json:"kind,omitempty"`
	Text    string    `json:"text,omitempty"`
	State   string    `json:"state,omitempty"`
	Expires time.Time `json:"expires,omitempty"`
	// Goal is the newest goal version the session was given. 0: it takes no
	// goal, or, with Close, must not get another turn for it.
	Goal int64 `json:"goal,omitempty"`
	Seq  int64 `json:"seq,omitempty"` // see CommandIdle
	// Read, with Idle, has the TextID of each message that the agent echoed before
	// the turn ended. A receipt does not say in which turn a message was read.
	Read []string `json:"read,omitempty"`
	// Full, with Pending: no place was free for the message.
	Full bool `json:"full,omitempty"`
	// Rules, with Open: the agent has Run.Rules as its system prompt, so the
	// first message comes without them.
	Rules bool `json:"rules,omitempty"`
	// By is who asked for it; set by the hub, never read from a runner.
	By string `json:"-"`
}

// MaxRead bounds CommandRequest.Read: an outbox has no more messages.
const MaxRead = 128

// TextID names the text of a message.
func TextID(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:16])
}

type SessionCommand struct {
	ID          string       `json:"id" bson:"id"`
	Keeper      string       `json:"keeper" bson:"keeper"`
	Kind        string       `json:"kind" bson:"kind"`
	Text        string       `json:"text,omitempty" bson:"text,omitempty"`
	State       string       `json:"state" bson:"state"`
	Goal        *SessionGoal `json:"goal,omitempty" bson:"goal,omitempty"`
	Expires     time.Time    `json:"expires" bson:"expires"`
	By          string       `json:"-" bson:"by,omitempty"`
	QueuedAt    *time.Time   `json:"-" bson:"queuedAt,omitempty"`
	DeliveredAt *time.Time   `json:"deliveredAt,omitempty" bson:"deliveredAt,omitempty"`
	FinishedAt  *time.Time   `json:"finishedAt,omitempty" bson:"finishedAt,omitempty"`
}

type CommandReply struct {
	Command *SessionCommand `json:"command,omitempty"`
	// Grant is returned only by the CAS winner. A read never permits a send.
	Grant bool `json:"grant,omitempty"`
	// Full: the hub noted now that no place is free. Never sent to a runner.
	Full bool `json:"-"`
}
