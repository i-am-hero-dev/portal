package task

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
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
	// AddScenarios appends the texts that the task does not have yet, and returns
	// how many it added and how many did not fit. Changes that others make at the
	// same moment stay.
	AddScenarios(ctx context.Context, taskID string, texts []string) (added, left int, err error)
	// CheckScenarios runs SetScenarios' checks and stores nothing, so a
	// caller writing several fields can refuse them all before the first
	// write.
	CheckScenarios(ctx context.Context, taskID string, items []ScenarioInput) error
	// SetVerdict is the owner's accept / reject of one scenario (HERO-142). revs is the
	// Task.ScenarioRevs of the page the owner judged on: with any other the verdict is refused.
	// On a @ci scenario its Heads must be those of PullHeads too (ErrHeadsOutdated).
	SetVerdict(ctx context.Context, taskID string, revs model.ScenarioRevs, scenarioID, verdict, note string) (*model.Task, error)
	// PullHeads are the heads of the open pull requests of the task, each a model.HeadKey.
	PullHeads(ctx context.Context, t *model.Task) ([]string, error)
	// CanMoveTo reports whether the task may go to status under its
	// project's workflow, without changing anything (HERO-253: a reject that
	// sends the task back checks it before writing the verdict).
	CanMoveTo(ctx context.Context, taskID, status string) error
}

// ErrAnswersChanged: a report stored other answers since they were read.
var ErrAnswersChanged = errx.Conflict("the scenario answers changed meanwhile: try again")

// ErrVerdictOutdated: the owner judged a text, an answer or a check that the task no longer has.
var ErrVerdictOutdated = errx.Conflict("the scenarios, their answers or their checks changed since this page was opened: copy your note if you wrote one, reload the page and judge again")

// ErrHeadsOutdated: the owner judged a @ci scenario for a commit that is not the last one any more.
var ErrHeadsOutdated = errx.Conflict("the pull requests of this task changed since this page was opened, and a @ci scenario is judged for its commit: copy your note if you wrote one, reload the page and judge again")

// ReviewAnswerKeeper keeps the answers of a verdict on the task.
type ReviewAnswerKeeper interface {
	// KeepReviewAnswers puts the answers of the review with this comment over those the
	// task has. false = newer work or a newer report replaced them, and nothing changed.
	// It is an error when the review is not stored with its commit sha.
	KeepReviewAnswers(ctx context.Context, taskID, commentID bson.ObjectID, sha string) (bool, error)
}

// ProdCheckStarter starts a Temporal workflow in the waiter to run a task's @prod checks.
type ProdCheckStarter interface {
	Start(ctx context.Context, tenantID, taskID string) (runID string, err error)
}

// ProdChecker queues a task's @prod checks and returns the execution ID.
type ProdChecker interface {
	RunProdChecks(ctx context.Context, taskID string) (runID string, err error)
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

// DeletedWork is a CommentStorage that still reads the deleted reports and reviews of a task,
// the oldest first.
type DeletedWork interface {
	DeletedWork(ctx context.Context, taskID bson.ObjectID) ([]*model.Comment, error)
}
