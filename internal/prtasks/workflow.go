package prtasks

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/api/enums/v1"
	workflowpb "go.temporal.io/api/workflow/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "prtasks.tie"
	ActivityName = "prtasks.read_and_tie"
	// readSignal carries the Input of a later event.
	readSignal = "read"
	// memoRead keeps the revision that a run read with success.
	memoRead = "read"
)

// pauses are between the reads of a list that does not have the head yet.
var pauses = []time.Duration{5 * time.Second, 30 * time.Second, 2 * time.Minute, 10 * time.Minute}

// Workflow reads after the last event that came. There is one per pull request, so two
// reads never write at once; an event that comes meanwhile has it read again.
func Workflow(ctx workflow.Context, in Input) error { //nolint:gocritic // a workflow takes its input by value
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		// A comparison of a long pull request is read page by page: up to a hundred pages.
		StartToCloseTimeout: 5 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 20, InitialInterval: 5 * time.Second, BackoffCoefficient: 2, MaximumInterval: 10 * time.Minute},
	})
	asked := workflow.GetSignalChannel(ctx, readSignal)
	// again: a callback asked for the revision in hand while it was read.
	used, again := 0, false
	// newer takes the waiting signals into in and says whether one asks for another read.
	newer := func(read string) (found bool) {
		for {
			var next Input
			if !asked.ReceiveAsync(&next) {
				return found
			}
			switch {
			case read != "" && next.revision() == read:
				in = next // the last event names what was compared: nothing to read for it
			case next.Callback && next.revision() == in.revision():
				again = true
			case next.PR.BaseSHA == "" && in.PR.BaseSHA != "":
				found = true // from a record: read once more, but the event's ask stays
			default:
				in, found = next, true
			}
		}
	}
	for {
		if newer("") {
			used = 0
		}
		again = false
		in.Last = used == len(pauses)
		var got Result
		err := workflow.ExecuteActivity(ctx, ActivityName, in).Get(ctx, &got)
		if newer(got.Read) {
			used = 0
			continue
		}
		// An ask without a base commit comes from a record: any read answers it.
		covered := err == nil && !got.Behind && (in.PR.BaseSHA == "" || got.Read == "" || got.Read == in.revision())
		if !covered && (err != nil || in.Last) && again {
			used = 0
			continue
		}
		switch {
		case err != nil:
			return fmt.Errorf("tie the tasks of a pull request: %w", err)
		case covered || in.Last && !got.Behind:
			return keep(ctx, got.Read)
		case in.Last:
			return fmt.Errorf("the commits of PR #%d do not have its head", in.PR.Number)
		}
		more := false
		settles := func() bool { more = newer(got.Read) || more; return more || got.Read == in.revision() }
		if _, err = workflow.AwaitWithTimeout(ctx, pauses[used], settles); err != nil {
			return fmt.Errorf("wait for the list of commits: %w", err)
		}
		if !more && got.Read == in.revision() {
			return keep(ctx, got.Read)
		}
		if more {
			used = 0
		} else {
			used++
		}
	}
}

// keep leaves in the memo the revision that was compared, for ReadIfNew.
func keep(ctx workflow.Context, read string) error {
	if read == "" {
		return nil
	}
	if err := workflow.UpsertMemo(ctx, map[string]any{memoRead: read}); err != nil {
		return fmt.Errorf("keep the revision that was read: %w", err)
	}
	return nil
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: ActivityName})
}

var _ delivery.PRTasks = (*Starter)(nil)

// Starter starts the workflow from the hub.
type Starter struct {
	TC    client.Client
	Queue string
}

// Read implements delivery.PRTasks.
func (s *Starter) Read(ctx context.Context, projectID bson.ObjectID, projectKey string, pr *model.PR) error {
	return s.signal(ctx, Input{TenantID: tenant.MustGet(ctx), ProjectID: projectID, ProjectKey: projectKey, PR: *pr})
}

// ReadIfNew implements delivery.PRTasks.
func (s *Starter) ReadIfNew(ctx context.Context, projectID bson.ObjectID, projectKey string, pr *model.PR) error {
	in := Input{TenantID: tenant.MustGet(ctx), ProjectID: projectID, ProjectKey: projectKey, PR: *pr, Callback: true}
	// Not found or not told: a read too many is harmless, one too few is not.
	d, err := s.TC.DescribeWorkflowExecution(ctx, in.workflowID(), "")
	if err == nil && wasRead(d.GetWorkflowExecutionInfo(), in.revision()) {
		return nil
	}
	return s.signal(ctx, in)
}

func wasRead(info *workflowpb.WorkflowExecutionInfo, revision string) bool {
	if info.GetStatus() != enums.WORKFLOW_EXECUTION_STATUS_COMPLETED {
		return false
	}
	kept, ok := info.GetMemo().GetFields()[memoRead]
	var got string
	return ok && converter.GetDefaultDataConverter().FromPayload(kept, &got) == nil && got == revision
}

func (s *Starter) signal(ctx context.Context, in Input) error { //nolint:gocritic // a workflow takes its input by value
	id := in.workflowID()
	if _, err := s.TC.SignalWithStartWorkflow(ctx, id, readSignal, in, client.StartWorkflowOptions{ID: id, TaskQueue: s.Queue}, WorkflowName, in); err != nil {
		return fmt.Errorf("start the read of the tasks of PR #%d: %w", in.PR.Number, err)
	}
	return nil
}
