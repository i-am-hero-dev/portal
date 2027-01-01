// Package prci records how the check of a pull request ended at its head: the check that
// the repo names in .iamhero/ci.yaml. An event of GitHub only starts the read, and the
// result is worked out from all runs that GitHub lists, so the order of the events does not
// matter. It is read in the waiter, never while an event is taken or a page is drawn.
package prci

import (
	"context"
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

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/event"
	evmodel "iamhero.dev/internal/event/model"
	livepage "iamhero.dev/internal/live"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "prci.record"
	ActivityName = "prci.read_and_record"
	// readSignal asks for a read that starts after it.
	readSignal = "read"
)

// settle is how long GitHub may take to list a run that it has just told of.
const settle = 30 * time.Second

// GitHub reads the runs of the check that a repo names.
type GitHub interface {
	// Result is that of the run that counts at the commit sha, nil when none passed or
	// failed yet or the repo names no check. delivery.ErrNoAccess: the App may not read it.
	Result(ctx context.Context, tenantID, repo, sha string) (*model.CIResult, error)
}

// Input names a commit in the record of one task.
type Input struct {
	TenantID string `json:"tenantID"`
	TaskID   string `json:"taskID"`
	Repo     string `json:"repo"`
	SHA      string `json:"sha"`
}

// Activity reads the result and writes it into the record.
type Activity struct {
	GitHub  GitHub
	Records delivery.Storage
	// Publisher is optional: open pages of the task then show the result at once.
	Publisher event.Publisher
}

// Run is safe to repeat: the same result is not written again.
func (a *Activity) Run(ctx context.Context, in Input) error {
	id, err := bson.ObjectIDFromHex(in.TaskID)
	if err != nil || in.TenantID == "" {
		return temporal.NewNonRetryableApplicationError("bad input", "BadInput", err)
	}
	ctx = tenant.Set(ctx, in.TenantID)
	rec, err := a.Records.Find(ctx, id)
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	if len(rec.HeadPRs(in.Repo, in.SHA)) == 0 {
		return nil // a new commit came
	}
	// Marks that this read settles. GitHub may not list the run of a newer event yet, so that
	// one stays due until a read that begins later has gone through.
	due := rec.ResultsDue(in.Repo, in.SHA, utc.Now().Add(-settle))
	res, err := a.GitHub.Result(ctx, in.TenantID, in.Repo, in.SHA)
	final := ""
	switch {
	case errors.Is(err, delivery.ErrNoAccess):
		final = "NoAccess"
	case errors.Is(err, prpolicy.ErrUnusable): // the file that names the check
		final = "UnusableRules"
	case err != nil:
		return fmt.Errorf("read the check at %s: %w", in.SHA, err)
	}
	if serr := a.keep(ctx, rec, in, res, due); serr != nil {
		return serr
	}
	if final != "" {
		return temporal.NewNonRetryableApplicationError(err.Error(), final, err)
	}
	return nil
}

// keep records res and that the reads of due are done. Without a result what is recorded
// stays: GitHub may leave out a run that was started again.
func (a *Activity) keep(ctx context.Context, rec *model.Delivery, in Input, res *model.CIResult, due map[int]bson.ObjectID) error {
	taken := false
	d, saved, err := delivery.Change(ctx, a.Records, rec, func(d *model.Delivery) bool {
		taken = false
		for _, number := range d.HeadPRs(in.Repo, in.SHA) {
			taken = res != nil && d.TakeCI(in.Repo, number, in.SHA, res) == nil || taken
		}
		if taken {
			d.UpdatedAt = utc.Now()
		}
		return d.ResultsRead(in.Repo, in.SHA, due) || taken
	})
	if err != nil {
		return err
	}
	if saved && taken {
		a.announce(ctx, d)
	}
	return nil
}

// announce has the open pages of the task show the record. A page that missed it catches
// up on its next refresh.
func (a *Activity) announce(ctx context.Context, d *model.Delivery) {
	if a.Publisher == nil {
		return
	}
	evt, err := evmodel.NewEvent(livepage.DeliveryChangedTopic, tenant.Get(ctx), "delivery-ci", map[string]string{"taskID": d.TaskID.Hex()})
	if err == nil {
		err = a.Publisher.Publish(ctx, evt)
	}
	if err != nil {
		activity.GetLogger(ctx).Warn("prci: could not announce a result", "task", d.TaskKey, "error", err)
	}
}

// Workflow reads at once and again when no event came for a while: GitHub may list the run
// late. The second read retries for about an hour, as long as its rate limit lasts.
func Workflow(ctx workflow.Context, in Input) error {
	read := func(tries int32) error {
		return workflow.ExecuteActivity(workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
			StartToCloseTimeout: time.Minute,
			RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: tries, InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: time.Minute},
		}), ActivityName, in).Get(ctx, nil)
	}
	asked := workflow.GetSignalChannel(ctx, readSignal)
	for {
		for asked.ReceiveAsync(nil) { //nolint:revive // the reads below cover all that came so far
		}
		if err := read(2); err != nil {
			workflow.GetLogger(ctx).Warn("the check is read once more", "repo", in.Repo, "error", err)
		}
		again, err := workflow.AwaitWithTimeout(ctx, settle, func() bool { return asked.Len() > 0 })
		if err != nil {
			return fmt.Errorf("wait before the second read: %w", err)
		}
		if again {
			continue
		}
		if err = read(70); asked.Len() == 0 {
			return err
		}
	}
}

// Register registers the workflows and their activities on the waiter's worker.
func Register(w worker.Worker, a *Activity, s *Sweep) {
	w.RegisterWorkflowWithOptions(SweepWorkflow, workflow.RegisterOptions{Name: sweepWorkflow})
	w.RegisterActivityWithOptions(s.Run, activity.RegisterOptions{Name: sweepActivity})
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: ActivityName})
}

var _ delivery.CIResults = (*Starter)(nil)

// Starter starts the workflow from the hub's webhook handler.
type Starter struct {
	TC    client.Client
	Queue string
}

// Read has the result at sha recorded. A workflow that runs reads it once more.
func (s *Starter) Read(ctx context.Context, taskID bson.ObjectID, repo, sha string) error {
	in := Input{TenantID: tenant.MustGet(ctx), TaskID: taskID.Hex(), Repo: repo, SHA: sha}
	id := fmt.Sprintf("prci-%s-%s-%s", in.TaskID, strings.ToLower(repo), sha)
	_, err := s.TC.SignalWithStartWorkflow(ctx, id, readSignal, nil, client.StartWorkflowOptions{ID: id, TaskQueue: s.Queue}, WorkflowName, in)
	if err != nil {
		return fmt.Errorf("start the read of the check at %s: %w", sha, err)
	}
	return nil
}
