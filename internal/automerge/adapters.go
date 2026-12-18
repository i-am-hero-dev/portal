package automerge

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// runListLimit bounds how many runs of a task are read for their PRs.
const runListLimit = 50

// RunLister is the part of the run storage the gate needs.
type RunLister interface {
	ListByTask(ctx context.Context, taskID bson.ObjectID, limit int64) ([]*model.Run, error)
}

// StorageRuns reads the PRs from the runs' delivery records (HERO-170).
type StorageRuns struct{ Store RunLister }

var _ Runs = StorageRuns{}

// PRs returns every PR a run of the task recorded. A record without a number
// (the runner's own gh may report only the URL) gets it from the URL.
func (r StorageRuns) PRs(ctx context.Context, taskID bson.ObjectID) ([]RunPR, error) {
	runs, err := r.Store.ListByTask(ctx, taskID, runListLimit)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	var out []RunPR
	for _, run := range runs {
		for _, d := range run.Deliveries {
			if d.PRURL == "" {
				continue
			}
			n := d.PRNumber
			if n == 0 {
				n = numberFromURL(d.PRURL)
			}
			out = append(out, RunPR{Repo: d.Repo, Number: n, URL: d.PRURL})
		}
	}
	return out, nil
}

// numberFromURL reads N from ".../pull/N"; 0 when it is not one.
func numberFromURL(url string) int {
	i := strings.LastIndex(url, "/pull/")
	if i < 0 {
		return 0
	}
	n, err := strconv.Atoi(url[i+len("/pull/"):])
	if err != nil {
		return 0
	}
	return n
}

// ServiceTasks does the task side through the task and comment services, so
// status rules, history, events and the live pages work as for any change.
type ServiceTasks struct {
	Tasks    taskdomain.Service
	Comments taskdomain.CommentService
}

var _ Tasks = ServiceTasks{}

// Get loads the task.
func (s ServiceTasks) Get(ctx context.Context, id bson.ObjectID) (*taskmodel.Task, error) {
	return s.Tasks.GetByID(ctx, id.Hex())
}

// Comment adds a system comment (the context actor is auto-merge).
func (s ServiceTasks) Comment(ctx context.Context, id bson.ObjectID, body string) error {
	_, err := s.Comments.CreateTyped(ctx, id.Hex(), body, taskmodel.CommentSystem)
	return err
}

// MoveStatus moves the task along the project's workflow. HandOverUnreported
// confirms a move to review while scenarios are not answered by a report:
// the merge is the hand-over, and the owner still accepts the task.
func (s ServiceTasks) MoveStatus(ctx context.Context, id bson.ObjectID, status string) error {
	_, err := s.Tasks.Update(ctx, id.Hex(), &taskdomain.UpdateInput{Status: &status, HandOverUnreported: status == taskmodel.StatusReview})
	return err
}
