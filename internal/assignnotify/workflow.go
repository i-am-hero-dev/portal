package assignnotify

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/push/service"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
)

// Names registered on the waiter's main task queue.
const (
	WorkflowName = "assignnotify.push"
	ActivityName = "assignnotify.push_user"
)

// Pusher sends one payload to all devices of a person; *push/service.Service.
type Pusher interface {
	NotifyUser(ctx context.Context, userID string, p service.Payload) error
}

// Workflow sends one notice. The activity retries only when the device list
// could not be read: the push itself never fails the activity (see NotifyUser).
func Workflow(ctx workflow.Context, n Notice) error {
	ao := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 4, InitialInterval: 5 * time.Second, BackoffCoefficient: 2},
	})
	return workflow.ExecuteActivity(ao, ActivityName, n).Get(ao, nil)
}

// Members answers whether a user belongs to a tenant (both hex ids). The
// tenant registry implements it; a personal tenant is its owner's by definition.
type Members interface {
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
}

// Activity sends the notice through the push service, after checking that the
// assignee is still a member of the task's tenant.
type Activity struct {
	Push    Pusher
	Members Members
	Log     *zap.Logger
}

// Run checks membership, then builds the payload and sends it. The check is
// done here, at delivery, not when the change happened: the notice may wait in
// the queue or be retried, and the person can be removed from the tenant in
// the meantime. A registry that cannot answer fails the attempt (it is retried)
// rather than sending: no answer is never "yes".
func (a *Activity) Run(ctx context.Context, n Notice) error {
	ok, err := a.Members.IsMember(ctx, n.TenantID, n.AssigneeID)
	if err != nil {
		return fmt.Errorf("check membership: %w", err)
	}
	if !ok {
		logctx.L(ctx, a.Log).Info("assignee notice dropped: not a member of the task's tenant", zap.String("task", n.TaskKey), zap.String("kind", string(n.Kind)))
		return nil
	}
	return a.Push.NotifyUser(ctx, n.AssigneeID, PayloadFor(n))
}

// PayloadFor is the push a notice becomes: a short heading naming what
// happened, the task title as the line below, and the task's page to open.
func PayloadFor(n Notice) service.Payload {
	if n.Kind == KindLimit || n.Kind == KindReviewLimit {
		return service.Payload{
			Title: clip(cmp.Or(n.Detail, "Orchestrator stopped for today"), 80), Body: clip(n.Title, 120),
			URL: "/projects/" + url.PathEscape(n.ProjectID) + "/settings/orchestrator", Tag: "orchestrator-" + string(n.Kind) + "-" + n.ProjectID,
		}
	}
	var head string
	switch n.Kind {
	case KindAssigned:
		head = "Assigned to you: " + n.TaskKey
	case KindStatus:
		head = n.TaskKey + " is now " + strings.ReplaceAll(n.Detail, "_", " ")
	default:
		head = "New comment on " + n.TaskKey
	}
	page := "/"
	if taskkey.Valid(n.TaskKey) {
		page = "/t/" + n.TaskKey
	}
	return service.Payload{Title: clip(head, 80), Body: clip(n.Title, 120), URL: page, Tag: "task-" + n.TaskKey + "-" + string(n.Kind)}
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Register registers the workflow and its activity on the waiter's worker.
func Register(w worker.Worker, a *Activity) {
	w.RegisterWorkflowWithOptions(Workflow, workflow.RegisterOptions{Name: WorkflowName})
	w.RegisterActivityWithOptions(a.Run, activity.RegisterOptions{Name: ActivityName})
}

// TemporalStarter starts the workflow from the hub.
type TemporalStarter struct {
	tc    client.Client
	queue string
}

// NewTemporalStarter is a starter on the waiter's main task queue.
func NewTemporalStarter(tc client.Client, queue string) *TemporalStarter {
	return &TemporalStarter{tc: tc, queue: queue}
}

// Start starts the workflow for n without waiting for it. The id is random:
// every call is one change, so there is nothing to deduplicate against, and
// two comments in a row are two pushes (the second replaces the first on the
// device, by tag).
func (s *TemporalStarter) Start(ctx context.Context, n Notice) error {
	id := "assign-notify-" + bson.NewObjectID().Hex()
	if _, err := s.tc.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: id, TaskQueue: s.queue}, WorkflowName, n); err != nil {
		return fmt.Errorf("start assignee notice: %w", err)
	}
	return nil
}
