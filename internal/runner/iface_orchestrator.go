package runner

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ErrSlotTaken: another live run has the slot (model.Orchestration).
var ErrSlotTaken = errx.Conflict("another live run has this place")

// ErrNotIdle: the session does not wait for a message, or is ending.
var ErrNotIdle = errx.Conflict("the session of the orchestrator does not wait for its next message")

// OrchestratorStart asks for a project's own orchestrator run. The caller
// decided that it may start.
type OrchestratorStart struct {
	ID         bson.ObjectID // of the new run
	ProjectID  bson.ObjectID
	ProjectKey string
	Goal       *taskmodel.Task
	Slot       string
	Rules      string // the same for every run: the system prompt
	Prompt     string // the first message
}

// ExecutorStart asks for a run that works on a task for the orchestrator.
type ExecutorStart struct {
	ID   bson.ObjectID // of the new run
	Task *taskmodel.Task
	Slot string
	// May is asked last, right before the run is stored; nil = nobody.
	May func(ctx context.Context) error
}
