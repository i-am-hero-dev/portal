package tierpredict

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Tiers is the tier service as the prediction needs it. The real one is
// tasktier/service.Service.
type Tiers interface {
	Applies(ctx context.Context, t *taskmodel.Task) (bool, error)
	Active(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error)
	// RecordPredicted stores name as the task's predicted tier ("" clears it).
	RecordPredicted(ctx context.Context, t *taskmodel.Task, name, reason string) error
	// RecordPredictedGen is RecordPredicted for prediction run gen, as one
	// conditional write: only while the owner set no tier and no newer run
	// wrote one. It reports whether it wrote (or had already written).
	RecordPredictedGen(ctx context.Context, t *taskmodel.Task, gen, name, reason string) (bool, error)
	// MarkPredictionStarted makes gen the task's newest run before the run is
	// stored: any older run's RecordPredictedGen is refused from then on, in
	// whatever state that run is.
	MarkPredictionStarted(ctx context.Context, t *taskmodel.Task, gen string) (bool, error)
}

// Tasks is the task service as the prediction needs it.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	Create(ctx context.Context, in *task.CreateInput) (*taskmodel.Task, error)
	Update(ctx context.Context, id string, in *task.UpdateInput) (*taskmodel.Task, error)
	AskQuestions(ctx context.Context, taskID string, items []task.QuestionInput) (*taskmodel.Task, []taskmodel.Question, error)
}

// Store keeps the runs. Every state change is a compare-and-set on the state,
// so a repeated delivery or a late result can never apply twice.
type Store interface {
	// Start stores a new running run and marks the task's earlier running, applying or
	// proposed ones superseded, in that order, so at most one is current.
	Start(ctx context.Context, r *Run) error
	Get(ctx context.Context, taskID, gen string) (*Run, error)
	// Latest returns the newest run of the task; ErrNoRun when it has none.
	Latest(ctx context.Context, taskID string) (*Run, error)
	// Move changes the state from one of from to to, setting fields; it
	// reports whether it did.
	Move(ctx context.Context, taskID, gen string, from []string, to string, set bson.D) (bool, error)
	// ListSplitRuns returns the tenant's runs that proposed a split (task id
	// and state only), for the calibration numbers.
	ListSplitRuns(ctx context.Context) ([]*Run, error)
	// SetQuestion records the id of the owner's question about the proposal.
	SetQuestion(ctx context.Context, taskID, gen, questionID string) error
	// ReserveChild fixes the id of the subtask of a part before it is created
	// and returns it: candidate when the part had none, else the id stored
	// first. The id outlives a crash, so a retry creates the same task, not a
	// second one. It fails when the run is not accepting.
	ReserveChild(ctx context.Context, taskID, gen, partID, candidate string) (string, error)
	EnsureIndexes(ctx context.Context) error
}
