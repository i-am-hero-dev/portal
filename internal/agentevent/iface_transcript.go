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
	// CloseIntervals ends every open interval of the session at `at`.
	CloseIntervals(ctx context.Context, sessionID string, at time.Time) error
	// IntervalsForSession returns all intervals of a session, oldest first.
	IntervalsForSession(ctx context.Context, sessionID string) ([]model.Interval, error)
	// IntervalsForTask returns all intervals of a task, oldest first.
	IntervalsForTask(ctx context.Context, taskID bson.ObjectID) ([]model.Interval, error)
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
	// SessionsByIDs returns the agent sessions (liveness state), one query.
	SessionsByIDs(ctx context.Context, sessionIDs []string) ([]model.Session, error)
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
	Save(ctx context.Context, in *model.TranscriptInput, machine string) (*TranscriptResult, error)
}

// TranscriptReader is the read side for the task page and MCP.
type TranscriptReader interface {
	// SessionsForTask lists the sessions that worked on the task and have a
	// transcript, newest first. The caller has already checked access to the
	// task (it loaded it through the task service).
	SessionsForTask(ctx context.Context, taskID bson.ObjectID) ([]model.SessionSummary, error)
	// Turns returns one page of a transcript; see model.TurnsQuery for the
	// scope rules. A session the caller cannot reach through any visible
	// task is reported as not found.
	Turns(ctx context.Context, q *model.TurnsQuery) (*model.TurnsPage, error)
}

// Transcripts is both sides; the hub wires one value to the upload API, the
// task page and MCP.
type Transcripts interface {
	TranscriptWriter
	TranscriptReader
}
