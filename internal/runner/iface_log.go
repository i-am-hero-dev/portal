package runner

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// Run log errors (HERO-167).
var (
	ErrNoRunLog = errx.NotFound("no log for this run")
	// ErrLogTooLarge is a chunk over proto.MaxLogChunk; handlers answer 413
	// (errx has no kind for it).
	ErrLogTooLarge = errx.Validation("log chunk is too large")
)

// RunLogStorage keeps the tail of each run's output.
type RunLogStorage interface {
	// Append adds text to the run's log and keeps the last
	// model.LogKeepRunes characters; replace sets the text instead (a
	// terminal snapshot). It creates the log with the first call.
	Append(ctx context.Context, tenantID string, runID, taskID bson.ObjectID, text string, replace bool, now time.Time) error
	// Get returns the log of a run of the tenant, ErrNoRunLog when none.
	Get(ctx context.Context, tenantID string, runID bson.ObjectID) (*model.RunLog, error)
	EnsureIndexes(ctx context.Context) error
}

// RunLogService takes the output a runner sends and shows it on the task.
type RunLogService interface {
	// Append stores a chunk from the runner of the run: its own live run
	// only, rate limited per run. replace sets the whole tail.
	Append(ctx context.Context, rn *model.Runner, runID string, chunk []byte, replace bool) error
	// Tail returns the task's newest run and its log (nil log when the run
	// sent none). It applies the caller's area scope through the task.
	Tail(ctx context.Context, taskID bson.ObjectID) (*model.Run, *model.RunLog, error)
}
