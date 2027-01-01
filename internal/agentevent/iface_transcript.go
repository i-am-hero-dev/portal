package agentevent

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// ErrTranscriptNotFound is returned by TranscriptStorage.FindTranscript.
var ErrTranscriptNotFound = errors.New("session transcript not found")

// IntervalStorage records which task a session worked on and when. It is
// separate from Storage so the event-only fakes of the ingest tests need
// not implement it; the Mongo storage implements both.
type IntervalStorage interface {
	// BindInterval closes the session's open intervals of OTHER tasks at
	// `at` and makes sure one is open for b (a second claim of the same
	// task, or any later event of a bound session, changes nothing). It
	// also clears expireAt of the session's transcript, so a transcript
	// that arrived before the claim is kept.
	BindInterval(ctx context.Context, sessionID string, b model.Binding, at time.Time) error
	// SwitchInterval ends one interval of the session and opens the next one.
	// Whoever does not find the first one as it was changes nothing.
	SwitchInterval(ctx context.Context, sessionID string, sw *model.IntervalSwitch) error
	// CloseIntervals ends every open interval of the session at `at`.
	CloseIntervals(ctx context.Context, sessionID string, at time.Time) error
	// IntervalsForSession returns all intervals of a session, oldest first.
	IntervalsForSession(ctx context.Context, sessionID string) ([]model.Interval, error)
	// IntervalsForTask returns all intervals of a task, oldest first.
	IntervalsForTask(ctx context.Context, taskID bson.ObjectID) ([]model.Interval, error)
	// IntervalsForTasks returns the intervals of all the tasks in one query,
	// oldest first.
	IntervalsForTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Interval, error)
	ReviewIntervals
}

// ReviewIntervals keeps the time sessions spent on reviews. No other read of
// IntervalStorage returns it.
type ReviewIntervals interface {
	// AddReviewInterval records that the session read the task from `from` to
	// `to`.
	AddReviewInterval(ctx context.Context, sessionID string, b model.Binding, from, to time.Time) error
	// SpendIntervals returns the intervals of the tasks with the reviews, oldest
	// first, each cut to what no other claim or review of its session pays for.
	SpendIntervals(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Interval, error)
	// Reviewed reports whether the session has reviewed a task.
	Reviewed(ctx context.Context, sessionID string) (bool, error)
}

// TranscriptStorage persists session transcripts, one document per session.
type TranscriptStorage interface {
	// UpsertTranscript creates or replaces the transcript of t.SessionID.
	// A payload older than the stored one (its LastAt is earlier) is
	// ignored, so two racing uploads cannot roll the record back.
	UpsertTranscript(ctx context.Context, t *model.Transcript) error
	// FindTranscript returns the transcript WITHOUT its turns;
	// ErrTranscriptNotFound when there is none.
	FindTranscript(ctx context.Context, sessionID string) (*model.Transcript, error)
	// TranscriptsBySessions returns transcripts without turns, one query.
	TranscriptsBySessions(ctx context.Context, sessionIDs []string) ([]model.Transcript, error)
	// TurnsRange returns up to n turns starting at index from.
	TurnsRange(ctx context.Context, sessionID string, from, n int) ([]model.Turn, error)
	// UsageBySessions returns only the usage entries of the sessions that
	// fall inside within, one query; a session without a transcript is missing from the result.
	UsageBySessions(ctx context.Context, sessionIDs []string, within model.UsageRange) ([]model.SessionUsage, error)
	// CoverageBySessions is UsageBySessions without the usage entries.
	CoverageBySessions(ctx context.Context, sessionIDs []string) ([]model.SessionUsage, error)
	// SessionsByIDs returns the agent sessions (liveness state), one query.
	SessionsByIDs(ctx context.Context, sessionIDs []string) ([]model.Session, error)
	// SessionsForTasks returns the sessions currently bound to any of the
	// tasks, whether or not they uploaded a transcript.
	SessionsForTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Session, error)
}

// TranscriptAppender publishes a cleaned suffix only if its base cursor
// still describes the stored transcript.
type TranscriptAppender interface {
	AppendTranscript(context.Context, model.TranscriptCursor, *model.Transcript) (bool, error)
	// ClearTranscriptCursor invalidates the observed prefix without removing cleaned data.
	ClearTranscriptCursor(context.Context, string, model.TranscriptCursor) error
}

// TranscriptDeltaWriter accepts a suffix. A changed base returns its current
// cursor through the conflict result so the client can reconcile immediately.
type TranscriptDeltaWriter interface {
	AcceptDelta(context.Context, []byte, bool, string, model.TranscriptCursor) (*TranscriptResult, *model.TranscriptCursor, error)
}

// TranscriptResult tells the uploader what happened.
type TranscriptResult struct {
	Turns int
	// Linked is true when the session worked on a task, so the transcript
	// does not expire.
	Linked bool
}

// TranscriptWriter stores uploaded transcripts.
type TranscriptWriter interface {
	// Accept takes the upload request: body is the request body as sent
	// (gzip when isGzip). The result's Turns is how many turns are stored, and
	// 0 when the cleaning runs after Accept returns.
	Accept(ctx context.Context, body []byte, isGzip bool, machine string) (*TranscriptResult, error)
}

// TranscriptReader is the read side for the task page and MCP.
type TranscriptReader interface {
	// SessionsForTask lists the sessions that worked on the task and have a
	// transcript, newest first. The caller has already checked access to the
	// task (it loaded it through the task service).
	SessionsForTask(ctx context.Context, taskID bson.ObjectID) ([]model.SessionSummary, error)
	// SessionsForTasks is SessionsForTask for many tasks with a fixed number
	// of queries; a task without sessions is missing from the map.
	SessionsForTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID][]model.SessionSummary, error)
	// Turns returns one page of a transcript; see model.TurnsQuery for the
	// scope rules. A session the caller cannot reach through any visible
	// task is reported as not found.
	Turns(ctx context.Context, q *model.TurnsQuery) (*model.TurnsPage, error)
}

// UsageReader sums the tokens a task's share of its sessions used, answer by
// answer. Not for a request: a long task has thousands of answers. Pages and
// MCP read the sums the waiter stores (internal/spend); the tests compare
// those with this.
type UsageReader interface {
	// UsageForTasks sums, for each task, the usage entries of the sessions
	// inside its intervals, per model: two queries however many tasks. A task
	// no session claimed is missing from the result. The caller has already
	// checked access to the tasks.
	UsageForTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.TaskUsage, error)
}

// CoverageReader says how many sessions worked on a task and how many of them
// have work without usage. It reads no answers, so there are no sums.
type CoverageReader interface {
	// CoverageForTasks fills Sessions, Unknown and Uploads of
	// UsageForTasks, and nothing else. The caller has already checked access to the tasks.
	CoverageForTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]model.TaskUsage, error)
}

// Transcripts is both sides; the hub wires one value to the upload API, the
// task page and MCP.
type Transcripts interface {
	TranscriptWriter
	TranscriptReader
}
