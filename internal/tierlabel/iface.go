// Package tierlabel keeps the tier:<name> labels of a task's open pull requests
// in step with the task's tier.
package tierlabel

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Tasks reads the task.
type Tasks interface {
	FindByID(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error)
}

// Tiers resolves the effective tier of a task.
type Tiers interface {
	TaskView(ctx context.Context, t *taskmodel.Task) (tasktier.TaskView, error)
}

// Records are the delivery records, which know the pull requests of a task.
type Records interface {
	Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
	HoldingPR(ctx context.Context, number int) ([]model.Delivery, error)
	LabelTargets(ctx context.Context) ([]model.Delivery, error)
}

// GitHub opens a repo as the iamhero GitHub App.
type GitHub interface {
	Open(ctx context.Context, tenantID string, projectID bson.ObjectID, repo string) (Repo, error)
}

// Repo is what the labels need of a repo.
type Repo interface {
	// PullLabels reads only the pull request itself, not its files.
	PullLabels(ctx context.Context, number int) (open bool, labels []string, err error)
	Label(ctx context.Context, number int, label string) error
	Unlabel(ctx context.Context, number int, label string) error
	// MakeLabel creates a label of the repo. One that exists, and a refusal, are no error.
	MakeLabel(ctx context.Context, name, color string) error
}
