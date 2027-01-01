// Package mergeclose closes a task when all its pull requests are merged and on production. The ok of
// the review came before the merge, so nobody comes back to the task by himself: this
// applies the rule that an orchestrator closes by, to the task as it is now, and says
// on the task what is left when the rule does not let it.
package mergeclose

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "mergeclose.task"
	ActivityName = "mergeclose.look_and_close"
	// lookSignal asks for a look that starts after it.
	lookSignal = "look"
)

// Input names the task. What it needs is read again at every look.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	// Say: this is the last look, so the task is told what keeps it open.
	Say bool `json:"say,omitempty"`
}

// Records reads the delivery record of a task.
type Records interface {
	Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
	delivery.DeployedRepos
}

// Rule is the rule an agent may close a task by, and that nothing came since which a
// session has to read. A refusal is a Conflict that says what is missing, and
// release.ErrWaitsForDeploy when that is the deploy alone.
type Rule interface {
	MayCloseUnread(ctx context.Context, t *taskmodel.Task) error
}

// Activity looks at a task and closes it.
type Activity struct {
	Records Records
	// Tasks has the gates of the hub: tier, reviews, pull requests, dependencies.
	Tasks automerge.Tasks
	Rule  Rule
	// Live starts the production checks of a task whose merges are all on production
	// since then, unless they ran after that; nil = none.
	Live func(ctx context.Context, taskID bson.ObjectID, since time.Time) error
	Said automerge.Said
	// Questions ends those that ask for a merge; nil = none.
	Questions Questions
}

// Run returns what keeps the task open, "" when it is closed or when closing it is not
// for this workflow. It is safe to repeat: a closed task is left alone, and so is one
// that somebody moved.
func (a *Activity) Run(ctx context.Context, in Input) (string, error) {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return "", temporal.NewNonRetryableApplicationError("bad input", "BadInput", err)
	}
	ctx = actor.Set(tenant.Set(ctx, in.TenantID), actor.Actor{ID: model.AutoMergeActor, Type: actor.TypeSystem, Name: model.AutoMergeActor})
	rec, err := a.Records.Find(ctx, id)
	if errors.Is(err, delivery.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("load the delivery record: %w", err)
	}
	if err = a.endQuestions(ctx, rec); err != nil {
		return "", err
	}
	merged, all := rec.AllMerged()
	if !all {
		return "", nil // the next merge asks again
	}
	t, err := a.Tasks.Get(ctx, id)
	if err != nil {
		return "", fmt.Errorf("load the task: %w", err)
	}
	if t.Status != taskmodel.StatusReview {
		return "", nil
	}
	if err = a.checkLive(ctx, rec); err != nil {
		return "", err
	}
	if err = a.Rule.MayCloseUnread(ctx, t); err == nil {
		_, err = a.Tasks.MoveStatus(ctx, t, taskmodel.StatusDone)
	}
	if err == nil || errors.Is(err, release.ErrWaitsForDeploy) {
		return "", nil // the marker of the deploy asks for the next look
	}
	if !automerge.Refused(err) {
		return "", fmt.Errorf("close %s after the merge: %w", t.Key, err)
	}
	why := err.Error()
	if in.Say {
		return why, a.say(ctx, t, merged, why)
	}
	return why, nil
}

// checkLive starts the production checks when the deploy came before the last pull
// request was settled: the marker found one open then, and does not come again. A
// refusal (the daily limit) holds nothing here: the scenarios stay unanswered, and the
// rule says so.
func (a *Activity) checkLive(ctx context.Context, rec *model.Delivery) error {
	deployed, err := a.Records.DeployedRepos(ctx, rec.ProjectID, rec.NotLiveRepos())
	if err != nil {
		return fmt.Errorf("the deployed repos of %s: %w", rec.TaskKey, err)
	}
	rec.SetDeployed(deployed) // the checks count from the same merges as the closing
	since, live := rec.MergesLive()
	if !live || a.Live == nil {
		return nil
	}
	if err := a.Live(ctx, rec.TaskID, since); err != nil && !automerge.Refused(err) {
		return fmt.Errorf("start the production checks of %s: %w", rec.TaskKey, err)
	}
	return nil
}

// say tells the task once for these merges and this reason.
func (a *Activity) say(ctx context.Context, t *taskmodel.Task, merged []*model.PR, why string) error {
	names := make([]string, len(merged))
	for i, p := range merged {
		names[i] = (&taskmodel.PullRef{Repo: p.Repo, Number: p.Number}).String()
	}
	body := fmt.Sprintf("Merged: %s. No pull request is open, but the task stays open: %s", strings.Join(names, ", "), why)
	sum := sha256.Sum256([]byte("mergeclose|" + body))
	key := hex.EncodeToString(sum[:])
	reserved, err := a.Said.Reserve(ctx, t.ID, key)
	if err != nil {
		return fmt.Errorf("reserve the comment on %s: %w", t.Key, err)
	}
	if !reserved {
		return nil
	}
	if err = a.Tasks.Comment(ctx, t.ID, body); err != nil {
		return errors.Join(fmt.Errorf("comment on %s: %w", t.Key, err), a.Said.Release(context.WithoutCancel(ctx), t.ID, key))
	}
	return nil
}

// pauses are between the looks. The tier of a change and the push that made the merge
// are told some seconds or minutes after the merge, and until then a rule refuses.
var pauses = []time.Duration{time.Minute, 4 * time.Minute, 10 * time.Minute}

// Workflow looks until the task is closed or the last look told what is left. There is
// one per task: a merge that comes meanwhile has it look again at once.
func Workflow(ctx workflow.Context, in Input) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 30, InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 5 * time.Minute},
	})
	asked := workflow.GetSignalChannel(ctx, lookSignal)
	for used := 0; ; {
		for asked.ReceiveAsync(nil) { //nolint:revive // the look below covers all that came so far
		}
		in.Say = used == len(pauses)
		var why string
		if err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &why); err != nil {
			if asked.Len() > 0 {
				continue
			}
			return fmt.Errorf("look at the merged task: %w", err)
		}
		if why == "" || in.Say {
			if asked.Len() > 0 {
				used = 0 // another merge
				continue
			}
			return nil
		}
		again, err := workflow.AwaitWithTimeout(ctx, pauses[used], func() bool { return asked.Len() > 0 })
		if err != nil {
			return fmt.Errorf("wait before the next look: %w", err)
		}
		if !again {
			used++
		}
	}
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: ActivityName})
}

var _ delivery.MergeLooks = (*Starter)(nil)

// Starter starts the workflow.
type Starter struct {
	TC    client.Client
	Queue string
}

// Look implements delivery.MergeLooks.
func (s *Starter) Look(ctx context.Context, taskID bson.ObjectID) error {
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: taskID.Hex()}
	id := "mergeclose-" + in.TaskID
	if _, err := s.TC.SignalWithStartWorkflow(ctx, id, lookSignal, nil, client.StartWorkflowOptions{ID: id, TaskQueue: s.Queue}, WorkflowName, in); err != nil {
		return fmt.Errorf("start the look at a merged task: %w", err)
	}
	return nil
}
