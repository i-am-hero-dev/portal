package task

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// ScenarioInput is one scenario in a SetScenarios call: ID of an existing
// one to keep or edit, or empty for a new one.
type ScenarioInput struct {
	ID   string
	Text string
}

// ScenarioEditor sets a task's acceptance scenarios (HERO-139). The list
// replaces the task's: kept ids stay (edited when the text differs), new
// entries get the next id, missing ids are removed.
type ScenarioEditor interface {
	SetScenarios(ctx context.Context, taskID string, items []ScenarioInput) (*model.Task, error)
	// CheckScenarios runs SetScenarios' checks and stores nothing, so a
	// caller writing several fields can refuse them all before the first
	// write.
	CheckScenarios(ctx context.Context, taskID string, items []ScenarioInput) error
	// RecordAnswers keeps the latest report's answers on the task (HERO-141).
	RecordAnswers(ctx context.Context, taskID string, answers []model.ScenarioResult) error
	// SetVerdict is the owner's accept / reject of one scenario (HERO-142).
	SetVerdict(ctx context.Context, taskID, scenarioID, verdict, note string) (*model.Task, error)
	// CanMoveTo reports whether the task may go to status under its
	// project's workflow, without changing anything (HERO-253: a reject that
	// sends the task back checks it before writing the verdict).
	CanMoveTo(ctx context.Context, taskID, status string) error
}

// ProdCheckStarter starts iamhero's own checks of a task's @prod scenarios
// (HERO-145, a Temporal workflow in the waiter). wait blocks until they ran.
type ProdCheckStarter interface {
	Start(ctx context.Context, tenantID, taskID string, wait bool) (passed, failed int, err error)
}

// ProdChecker runs a task's @prod checks on demand and waits for them.
type ProdChecker interface {
	RunProdChecks(ctx context.Context, taskID string) (passed, failed int, err error)
}

// CalibrationReader counts the owner's verdicts per agent, evidence kind and
// confidence (HERO-143).
type CalibrationReader interface {
	Calibration(ctx context.Context) (model.Calibration, error)
}

// RunScopeEditor sets the extra projects an agent run on a task may reach
// (HERO-286). projectExists checks each key in the caller's tenant.
type RunScopeEditor interface {
	SetRunScope(ctx context.Context, taskID string, scope []model.RunScopeEntry, projectExists func(context.Context, string) bool) (*model.Task, error)
	// CheckRunScope runs SetRunScope's checks and stores nothing.
	CheckRunScope(ctx context.Context, scope []model.RunScopeEntry, projectExists func(context.Context, string) bool) error
}
