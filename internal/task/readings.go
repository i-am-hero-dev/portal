package task

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Errors of a reading.
var (
	ErrBeingRead        = errx.Conflict("the text of the task is being read already")
	ErrReadAlready      = errx.Conflict("this text of the task was read already")
	ErrReadingNotYours  = errx.Conflict("this reading is not in progress any more, or it is of another session. Nothing was stored")
	ErrReadingNotNeeded = errx.Conflict("somebody worked on the task already: its text is read only before the first hand-out")
)

// Readings keeps the review of a task's text before its first hand-out.
type Readings interface {
	// StartReading records that sessionID reads the text of t as it is in t. Refused
	// while that text is being read, once it was answered, and when the task or its
	// reading is not the one in t any more.
	StartReading(ctx context.Context, t *model.Task, id bson.ObjectID, sessionID string, ttl time.Duration) (*model.Reading, error)
	// SaveAnswer keeps what the reader said and returns the task with it. It lets
	// nothing pass before PublishAnswer. Sent again it returns what was saved first;
	// another outcome is refused.
	SaveAnswer(ctx context.Context, taskID, id bson.ObjectID, sessionID string, a *model.ReadingAnswer) (*model.Task, error)
	// PublishAnswer makes the saved answer count.
	PublishAnswer(ctx context.Context, taskID, id bson.ObjectID) error
	// ExpireReading ends one whose session is over without an answer: another can
	// start, and the orchestrator is told as for one that ran out.
	ExpireReading(ctx context.Context, taskID, id bson.ObjectID) error
	// EndReading ends one that takes no answer any more and says why. noReader: it
	// could not start, so the orchestrator is told when a reader is there.
	EndReading(ctx context.Context, taskID, id bson.ObjectID, why string, noReader bool) error
	// NoReader are the open tasks of the project whose reading waits for a reader.
	NoReader(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error)
	// ReadBefore are the open tasks of the project that a reader answered about, with their
	// text of now or an earlier one, and that never went to a session.
	ReadBefore(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error)
	// SawReaders keeps the kinds of readers that are there now for such a reading. A
	// kind that was not there at the last look makes it readable.
	SawReaders(ctx context.Context, t *model.Task, kinds []string, at time.Time) error
	// HandedOut records the first hand-out; a later one changes nothing.
	HandedOut(ctx context.Context, taskID bson.ObjectID, skipped *model.ReadingSkip) error
}

// ReadingStorage is the storage side. Each write is one conditional update and
// reports whether its condition held.
type ReadingStorage interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*model.Task, error)
	// SetReading stores r while the task has the revision and the reading of t, with the
	// same outcome and back, unless that one is of the same text and runs at now or was answered.
	SetReading(ctx context.Context, t *model.Task, r *model.Reading, now time.Time) (bool, error)
	// SaveAnswer is for the reading with this id and session that has no answer and
	// was not ended. A back is marked on the reading in the same write.
	SaveAnswer(ctx context.Context, taskID, id bson.ObjectID, sessionID string, a *model.ReadingAnswer) (bool, error)
	// PublishAnswer is for the reading with this id whose saved answer has this
	// outcome and does not count yet.
	PublishAnswer(ctx context.Context, taskID, id bson.ObjectID, outcome string, now time.Time) (bool, error)
	// ExpireReading is for the reading with this id that is live at now.
	ExpireReading(ctx context.Context, taskID, id bson.ObjectID, now time.Time) (bool, error)
	// EndReading is for the reading with this id, without an outcome.
	EndReading(ctx context.Context, taskID, id bson.ObjectID, why string, noReader bool, now time.Time) (bool, error)
	FindNoReader(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error)
	FindReadBefore(ctx context.Context, projectID bson.ObjectID) ([]model.Task, error)
	// SetReaders is for the reading with this id that waits for a reader. at is nil
	// when no kind is new.
	SetReaders(ctx context.Context, taskID, id bson.ObjectID, kinds []string, at *time.Time) (bool, error)
	// SetFirstHandOut is for a task without one.
	SetFirstHandOut(ctx context.Context, taskID bson.ObjectID, h *model.HandedOut) (bool, error)
}
