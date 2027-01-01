package automerge

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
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

// OpenedPRs are the PRs that iamhero opened for sessions of the task.
func OpenedPRs(rec *deliverymodel.Delivery) []RunPR {
	out := make([]RunPR, 0, len(rec.Opened))
	for i := range rec.Opened {
		out = append(out, RunPR{Repo: rec.Opened[i].Repo, Number: rec.Opened[i].Number, URL: rec.Opened[i].URL})
	}
	return out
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
	Heads    taskdomain.OpenHeads     // for RestoreReview; nil = no pull requests
	Backs    taskdomain.StandingBacks // for RestoreReview; nil = no automatic reviews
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

// Blocker is Comment with the type blocker.
func (s ServiceTasks) Blocker(ctx context.Context, id bson.ObjectID, body string) error {
	_, err := s.Comments.CreateTyped(ctx, id.Hex(), body, taskmodel.CommentBlocker)
	return err
}

// RestoreReview undoes the move of a back that an ok on its commit replaced.
func (s ServiceTasks) RestoreReview(ctx context.Context, id bson.ObjectID) error {
	_, err := (&taskdomain.ReviewRestorer{Tasks: s.Tasks, Comments: s.Comments, Heads: s.Heads, Backs: s.Backs}).Restore(ctx, id)
	return err
}

// MoveStatus moves the task along the project's workflow, unless somebody moved
// it since the caller read it as seen: closing it is the last word, and a task
// handed over again is in another round. HandOverUnreported
// confirms a move to review while scenarios are not answered by a report:
// the merge is the hand-over, and the owner still accepts the task.
func (s ServiceTasks) MoveStatus(ctx context.Context, seen *taskmodel.Task, to string) (moved bool, err error) {
	merged := to == taskmodel.StatusReview
	return s.move(ctx, seen, taskdomain.UpdateInput{Status: &to, HandOverUnreported: merged, FromWorkStatus: merged})
}

// MoveFor is MoveStatus for the verdict of the key, which the step in the history names. It
// asks still right before each try of the write.
func (s ServiceTasks) MoveFor(ctx context.Context, seen *taskmodel.Task, to, key string, still func(context.Context) (bool, error)) (moved bool, err error) {
	return s.moveWhile(ctx, seen, &taskdomain.UpdateInput{Status: &to, MovedFor: key}, still)
}

// MoveForConflict implements Tasks.
func (s ServiceTasks) MoveForConflict(ctx context.Context, seen *taskmodel.Task, key string, still func(context.Context) (bool, error)) (moved bool, err error) {
	work := taskmodel.StatusInProgress
	return s.moveWhile(ctx, seen, &taskdomain.UpdateInput{Status: &work, MovedFor: key, ConflictBack: true}, still)
}

// SendBack is MoveStatus to in progress because of a back on the commit sha.
func (s ServiceTasks) SendBack(ctx context.Context, seen *taskmodel.Task, sha string) (moved bool, err error) {
	work := taskmodel.StatusInProgress
	return s.move(ctx, seen, taskdomain.UpdateInput{Status: &work, SentBackAt: sha})
}

func (s ServiceTasks) move(ctx context.Context, seen *taskmodel.Task, in taskdomain.UpdateInput) (moved bool, err error) { //nolint:gocritic // each caller makes its own
	return s.moveWhile(ctx, seen, &in, nil)
}

// moveWhile asks still, nil = yes, after the task was read and right before it is written.
func (s ServiceTasks) moveWhile(ctx context.Context, seen *taskmodel.Task, in *taskdomain.UpdateInput, still func(context.Context) (bool, error)) (moved bool, err error) {
	_, err = taskdomain.UpdateCompared(ctx, s.Tasks, seen.ID.Hex(), func(t *taskmodel.Task) (*taskdomain.UpdateInput, error) {
		if moved = !t.MovedSince(seen); moved && still != nil {
			var serr error
			if moved, serr = still(ctx); serr != nil {
				return nil, serr
			}
		}
		if !moved {
			return nil, nil
		}
		return in, nil
	})
	return moved && err == nil, err
}
