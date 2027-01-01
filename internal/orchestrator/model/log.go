package model

import "time"

const (
	// MaxReasons and MaxSteps bound what one run keeps for its log.
	MaxReasons = 30
	MaxSteps   = 30
)

// EventHeartbeat is the reason of a run that no event started.
const EventHeartbeat EventKind = "heartbeat"

// WhoHold is Reason.Who of a back whose task is on hold.
const WhoHold = "on hold"

// Reason is one thing that woke the orchestrator.
type Reason struct {
	Kind    EventKind `bson:"kind"`
	TaskKey string    `bson:"taskKey,omitempty"` // "" for one that is about no task
	// Who is the session of an EventAsks, an EventIdle, an EventStuck or an EventReviewer, which are told once,
	// the commit of an EventHoldsMain, the comment of an EventUnanswered, who has the task of an EventVerdict
	// or EventBack that was sent back (a session, "claimed", or WhoHold), or the step an EventUnreviewed needs.
	Who string `bson:"who,omitempty"`
	// Asks: this EventReady or EventReview is about a task that only the run brings on its
	// way. Only for NewLog, not stored.
	Asks bool `bson:"-"`
}

// Told is a back that the first message of a run said can be started now.
type Told struct {
	TaskKey string `bson:"taskKey"`
	// After is when a session last got it, or the back itself: nobody had it after that.
	After time.Time `bson:"after"`
}

// Step is one call of a run of the orchestrator that changed something, or one
// that was refused. It is read from the stored session of the run: an
// assignment or a review on a task is overwritten by the next one.
type Step struct {
	At      time.Time `bson:"at"`
	Tool    string    `bson:"tool"`              // the MCP tool
	TaskKey string    `bson:"taskKey,omitempty"` // of a new task, its own key
	Who     string    `bson:"who,omitempty"`     // the session or the reviewer it chose
	SHA     string    `bson:"sha,omitempty"`     // the commit it is about
	// SessionID is the session of the call; Who may be its name. Only for MissedBy, not stored.
	SessionID string `bson:"-"`
	Note      string `bson:"note,omitempty"`  // why: the note, reason or title it gave
	Error     string `bson:"error,omitempty"` // what the refusal said; "" when it worked
}

// Log is what a run of the orchestrator did.
type Log struct {
	// Kept is false for a run from before the steps were written down: nothing
	// is known about it.
	Kept bool `bson:"kept"`
	// Open: the steps are not read to the end of the run yet. Partial: they are
	// read, but the session of the run is not stored as a whole, or a call in it
	// cannot be read, so it may have done more.
	Open    bool `bson:"open,omitempty"`
	Partial bool `bson:"partial,omitempty"`
	// Woke is what started it, ReasonCount how many there were in all.
	Woke        []Reason `bson:"woke,omitempty"`
	ReasonCount int      `bson:"reasonCount,omitempty"`
	// Asks are the tasks among all the reasons, also those not kept in Woke, that need a
	// step or a reason. nil in a log from before they were kept.
	Asks []string `bson:"asks"`
	// MissedComments are the comments of EventUnanswered reasons that no call of the run named.
	MissedComments []string `bson:"missedComments,omitempty"`
	// Told are the free backs that the message named. Those that it had no room for are not
	// in it, those that Woke had no room for are.
	Told []Told `bson:"told,omitempty"`
	// Ready are the new tasks that somebody could start, and FreeSessions the ids of the
	// sessions that could take one when the run began.
	Ready        []string `bson:"ready,omitempty"`
	FreeSessions []string `bson:"freeSessions,omitempty"`
	// Steps are the first MaxSteps ones, StepCount is how many there were.
	Steps     []Step `bson:"steps,omitempty"`
	StepCount int    `bson:"stepCount,omitempty"`
	// Refused are the refused calls among the steps that are not kept, up to
	// MaxSteps of them.
	Refused []Step `bson:"refused,omitempty"`
	// Tools counts every call of the session by the name of its tool, the most
	// used first; nil in a log from before they were counted.
	Tools []ToolCount `bson:"tools,omitempty"`
	// Missed are the tasks among what woke the run that it did nothing about and gave no
	// reason for. Empty also when that is not known: the log is open or partial, or from
	// before they were looked for.
	Missed []string `bson:"missed,omitempty"`
}

// ToolCount is how often a run called a tool, and how many of the calls failed.
type ToolCount struct {
	Tool   string `bson:"tool"`
	Count  int    `bson:"count"`
	Errors int    `bson:"errors,omitempty"`
}

// ToolUse is one call of a run.
type ToolUse struct {
	At    time.Time
	Tool  string
	Input string // the beginning
	Error string // "" when it worked
	// NoAnswer: the run ended before the answer, or the answer is not stored.
	NoAnswer bool
}

// NewLog is the log of a run that starts for these reasons, the newest last.
func NewLog(woke []Reason) *Log {
	l := &Log{Kept: true, Open: true, ReasonCount: len(woke), Woke: woke}
	l.Asks, l.Ready = asking(woke)
	if n := len(woke) - MaxReasons; n > 0 {
		l.Woke = woke[n:]
	}
	return l
}

// logTool is the tool that writes to the project's WAL.
const logTool = "wal_append"

// Known: these are all the steps the run made.
func (l *Log) Known() bool { return l.Kept && !l.Open && !l.Partial }

// ChangedNothing: it is known that no step of the run changed a task or a
// commit. An entry in the WAL is not a change.
func (l *Log) ChangedNothing() bool {
	for i := range l.Steps {
		if s := &l.Steps[i]; s.Error == "" && s.Tool != logTool {
			return false
		}
	}
	return l.Known() && l.StepCount <= len(l.Steps)
}
