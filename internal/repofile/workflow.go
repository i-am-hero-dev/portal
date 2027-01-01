package repofile

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName   = "repofile.sync"
	syncActivity   = "repofile.read_and_store"
	giveUpActivity = "repofile.give_up"
	// againSignal asks for a sync that starts after it.
	againSignal = "again"
)

// Input names the task whose linked files are synced. Without a task it is the
// sweep of the files of deleted tasks.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID,omitempty"`
	// Links are the files that GiveUp answers; none means all without an answer.
	Links []string `json:"links,omitempty"`
}

// Workflow syncs the files of one task. Every start is also a signal: links that
// change during a sync end its wait for the next try, and another sync starts
// with all its tries. They last about half an hour; then the links that were
// tried are answered as failed and stay so.
func Workflow(ctx workflow.Context, in Input) error {
	again := workflow.GetSignalChannel(ctx, againSignal)
	for {
		for again.ReceiveAsync(nil) { //nolint:revive // the sync below covers all that came so far
		}
		changed, err := syncOnce(ctx, again, in)
		if err != nil && !changed {
			workflow.GetLogger(ctx).Warn("linked repo files not read", "error", err)
			if err = giveUp(ctx, in, err); err != nil && !again.ReceiveAsync(nil) {
				return err
			}
			if err != nil {
				continue // the links changed meanwhile: they get their own sync
			}
		}
		if !changed && !again.ReceiveAsync(nil) {
			return nil
		}
	}
}

// syncOnce runs the sync with its tries, and stops trying when the links
// changed. A try that runs is waited for, so two never write at once.
func syncOnce(ctx workflow.Context, again workflow.ReceiveChannel, in Input) (changed bool, err error) {
	ctx, cancel := workflow.WithCancel(workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		WaitForCancellation: true,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 10 * time.Minute, MaximumAttempts: 10,
		},
	}))
	defer cancel()
	try := workflow.ExecuteActivity(ctx, syncActivity, in)
	workflow.NewSelector(ctx).
		AddFuture(try, func(workflow.Future) {}).
		AddReceive(again, func(c workflow.ReceiveChannel, _ bool) {
			c.Receive(ctx, nil)
			changed = true
			cancel()
		}).Select(ctx)
	return changed, try.Get(ctx, nil)
}

// giveUp answers the links that failed.
func giveUp(ctx workflow.Context, in Input, failed error) error {
	var app *temporal.ApplicationError
	if errors.As(failed, &app) && app.HasDetails() {
		if err := app.Details(&in.Links); err != nil {
			return err
		}
	}
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 10 * time.Minute, MaximumAttempts: 10},
	})
	return workflow.ExecuteActivity(ctx, giveUpActivity, in).Get(ctx, nil)
}

// Register registers the workflow and its activities on the waiter's worker.
func Register(w worker.Registry, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Sync, activity.RegisterOptions{Name: syncActivity})
	w.RegisterActivityWithOptions(a.GiveUp, activity.RegisterOptions{Name: giveUpActivity})
}

var (
	_ task.LinkFilesHook = (*Starter)(nil)
	_ project.DeleteHook = (*Starter)(nil)
)

// StartStore is the stored state that a start changes. It drops and notes here only
// when the sync itself cannot start.
type StartStore interface {
	Forget(ctx context.Context, taskID bson.ObjectID, links []string) error
	Keep(ctx context.Context, taskID bson.ObjectID, links []string) error
	Note(ctx context.Context, f *File) error
}

var _ StartStore = (*Store)(nil)

// Starter starts the sync from the hub when the links of a task change.
type Starter struct {
	TC    client.Client
	Queue string
	Store StartStore
	Tasks Tasks
}

// OnLinkFiles starts the sync. A file that failed before and is linked again is
// read again. When the sync cannot start, the added files say so on the task,
// and those that are not linked any more are dropped here.
func (s *Starter) OnLinkFiles(ctx context.Context, taskID bson.ObjectID, added []string) error {
	if len(added) > 0 {
		if err := s.Store.Forget(ctx, taskID, added); err != nil {
			return err
		}
	}
	err := s.start(ctx, "repofile-"+taskID.Hex(), Input{TenantID: tenant.MustGet(ctx), TaskID: taskID.Hex()})
	if err == nil {
		return nil
	}
	// The request may be what ended the start: this has to be written anyway.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	failed := []error{err}
	failed = append(failed, s.note(ctx, taskID, added))
	_, late, err := keepLinked(ctx, s.Tasks, s.Store, taskID)
	return errors.Join(append(failed, err, s.note(ctx, taskID, late))...)
}

// note says on the task that these links are not being read.
func (s *Starter) note(ctx context.Context, taskID bson.ObjectID, links []string) error {
	failed := make([]error, 0, len(links))
	for _, link := range links {
		unread := &File{TaskID: taskID, Link: link, ReadAt: utc.Now(), NotStarted: true, Problem: "the read did not start. Add the link again to retry"}
		failed = append(failed, s.Store.Note(ctx, unread))
	}
	return errors.Join(failed...)
}

// OnProjectDeleted drops the files of the tasks that went with the project.
func (s *Starter) OnProjectDeleted(ctx context.Context, _ bson.ObjectID) error {
	tid := tenant.MustGet(ctx)
	return s.start(ctx, "repofile-sweep-"+tid, Input{TenantID: tid})
}

func (s *Starter) start(ctx context.Context, id string, in Input) error {
	_, err := s.TC.SignalWithStartWorkflow(ctx, id, againSignal, nil, client.StartWorkflowOptions{ID: id, TaskQueue: s.Queue}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start the read of linked repo files: %w", err)
	}
	return nil
}
