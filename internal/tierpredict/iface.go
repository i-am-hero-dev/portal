package tierpredict

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Tiers is the tier service as the prediction needs it. The real one is
// tasktier/service.Service.
type Tiers interface {
	Applies(ctx context.Context, t *taskmodel.Task) (bool, error)
	Active(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error)
	// RecordPredictedGen stores name as the task's predicted tier ("" clears
	// it) for prediction run gen, as one conditional write: only while the owner set no tier and no newer run
	// wrote one. It reports whether it wrote (or had already written).
	RecordPredictedGen(ctx context.Context, t *taskmodel.Task, gen, name, reason string) (bool, error)
	// MarkPredictionStarted makes gen the task's newest run before the run is
	// stored: any older run's RecordPredictedGen is refused from then on, in
	// whatever state that run is.
	MarkPredictionStarted(ctx context.Context, t *taskmodel.Task, gen string) (bool, error)
	// MarkCreationStarted is MarkPredictionStarted for the run of a new task; false also
	// when the security scan has seeded the task's tier already.
	MarkCreationStarted(ctx context.Context, t *taskmodel.Task, gen string) (bool, error)
	// TakeOverPrediction moves the started mark from oldGen to newGen only
	// while no newer prediction started or wrote; false = one did.
	TakeOverPrediction(ctx context.Context, t *taskmodel.Task, oldGen, newGen string) (bool, error)
}

// Tasks is the task service as the prediction needs it.
type Tasks interface {
	GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	// CloseSplitOffers answers the task's open split questions as moot.
	CloseSplitOffers(ctx context.Context, taskID, why string) error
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
	// ListProposed returns the proposed runs of every tenant (see Settler).
	ListProposed(ctx context.Context) ([]*Run, error)
	// ListSettledUnwritten returns, for every tenant, the applied runs with
	// parts and no note: the candidates for a settling that wrote nothing.
	ListSettledUnwritten(ctx context.Context) ([]*Run, error)
	// ListSplitRuns returns the tenant's runs that proposed a split (task id
	// and state only), for the calibration numbers.
	ListSplitRuns(ctx context.Context) ([]*Run, error)
	EnsureIndexes(ctx context.Context) error
}
