package temporal

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// nudgeTime bounds what a nudge may add to the request that caused it.
const nudgeTime = 300 * time.Millisecond

// keepTime is the same after the settings changed, which is rare. An orchestrator that was
// just turned on has no workflow yet: without its nudge it waits for the next sweep.
const keepTime = 5 * time.Second

// Active lists the orchestrators that are on and not paused.
type Active interface {
	Active(ctx context.Context, tenantID string) ([]model.Settings, error)
}

// Signaler starts or signals a workflow; client.Client is one.
type Signaler interface {
	SignalWithStartWorkflow(ctx context.Context, workflowID, signalName string, signalArg any, options client.StartWorkflowOptions, workflow any, workflowArgs ...any) (client.WorkflowRun, error)
}

// Nudges tells the workflows of projects that something happened. Temporal
// keeps the nudge while the waiter is down. It says neither what happened nor
// that it matters: the look finds out. Only Keep has something to tell. One that is lost is only logged: the
// next one, or the sweep some minutes later, finds the same events.
type Nudges struct {
	Orchestrators Active
	Temporal      Signaler
	Queue         string
	Log           *zap.Logger
}

// Project nudges one project of the tenant in ctx, whether it is on or not.
func (n *Nudges) Project(ctx context.Context, projectID bson.ObjectID) {
	n.one(ctx, projectID, nil, nudgeTime)
}

// Keep is Project after a change of the settings, and gives the workflow the budget
// notices that could not be written. Nobody else has either, so it waits longer for
// Temporal.
func (n *Nudges) Keep(ctx context.Context, projectID bson.ObjectID, unsent []orchestrator.BudgetNotice) {
	n.one(ctx, projectID, unsent, keepTime)
}

func (n *Nudges) one(ctx context.Context, projectID bson.ObjectID, unsent []orchestrator.BudgetNotice, wait time.Duration) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wait)
	defer cancel()
	if err := n.signal(ctx, tenant.MustGet(ctx), projectID, unsent); err != nil {
		logctx.L(ctx, n.Log).Warn("orchestrator not nudged", zap.String("project_id", projectID.Hex()), zap.Int("lost_notices", len(unsent)), zap.Error(err))
	}
}

// Tenant nudges the active projects of a tenant.
func (n *Nudges) Tenant(ctx context.Context, tenantID string) {
	n.some(ctx, tenantID, func(*model.Settings) bool { return true })
}

// Session nudges the projects of the tenant in ctx that may use the session,
// for tasks or for reviews.
func (n *Nudges) Session(ctx context.Context, sessionID string) {
	n.some(ctx, tenant.MustGet(ctx), func(s *model.Settings) bool {
		return slices.Contains(s.Sessions, sessionID) || slices.Contains(s.Reviewers, sessionID)
	})
}

func (n *Nudges) some(ctx context.Context, tenantID string, which func(*model.Settings) bool) {
	if tenantID == "" {
		return // All is for every tenant
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), nudgeTime)
	defer cancel()
	if err := n.nudge(ctx, tenantID, which); err != nil {
		logctx.L(ctx, n.Log).Warn("orchestrators not nudged", zap.String("tenant", tenantID), zap.Error(err))
	}
}

// All nudges every active project, for the start of the waiter and the sweep: it gives
// a project its workflow when that is missing.
func (n *Nudges) All(ctx context.Context) error {
	return n.nudge(ctx, "", func(*model.Settings) bool { return true })
}

func (n *Nudges) nudge(ctx context.Context, tenantID string, which func(*model.Settings) bool) error {
	active, err := n.Orchestrators.Active(ctx, tenantID)
	if err != nil {
		return err
	}
	var errs []error
	for i := range active {
		if s := &active[i]; which(s) {
			errs = append(errs, n.signal(ctx, s.TenantID, s.ProjectID, nil))
		}
	}
	return errors.Join(errs...)
}

func (n *Nudges) signal(ctx context.Context, tenantID string, projectID bson.ObjectID, unsent []orchestrator.BudgetNotice) error {
	id := "orchestrator-wake-" + projectID.Hex()
	_, err := n.Temporal.SignalWithStartWorkflow(ctx, id, Signal, News{Unsent: unsent}, client.StartWorkflowOptions{ID: id, TaskQueue: n.Queue},
		WorkflowName, Input{TenantID: tenantID, ProjectID: projectID.Hex()})
	if err != nil {
		return fmt.Errorf("nudge the orchestrator of %s: %w", projectID.Hex(), err)
	}
	return nil
}

// Publisher nudges after each event about a task or a release that next published.
func (n *Nudges) Publisher(next event.Publisher) event.Publisher { return &publisher{next, n} }

type publisher struct {
	event.Publisher
	nudges *Nudges
}

// Publish implements event.Publisher. The task is stored by now, so the nudge
// goes out also when the event did not. The state of a run has a nudge of its own.
func (p *publisher) Publish(ctx context.Context, e *eventmodel.Event) error {
	err := p.Publisher.Publish(ctx, e)
	if e.EventType == live.ReleaseChangedTopic || strings.HasPrefix(e.EventType, "task.") && e.EventType != live.RunChangedTopic {
		p.nudges.Tenant(ctx, e.TenantID)
	}
	return err
}
