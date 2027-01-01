package temporal

import (
	"context"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Names of the two passes on the waiter's main task queue. The drain reads the outbox of
// marked tasks every minute; the scan reads the tasks changed within a day every ten
// minutes, for a mark that was never stored. Each has a schedule of its own, so a long
// drain never makes the scan wait for its next turn.
const (
	SweepName     = "epicqa.sweep"
	sweepActivity = "epicqa.sweep_once"
	sweepSchedule = "epic-qa-sweep"
	ScanName      = "epicqa.scan"
	scanActivity  = "epicqa.scan_once"
	scanSchedule  = "epic-qa-scan"
)

const (
	// sweepEvery is how long a marked task waits at most before its epic is asked about,
	// while a drain gets through all rows within drainTime.
	sweepEvery = time.Minute
	scanEvery  = 10 * time.Minute
	// passTimeout lets two activity attempts of 2 minutes finish; a schedule skips a run
	// while one is still going.
	passTimeout = 5 * time.Minute
	// sweepBack is how long an event can be lost and still be made up for by the scan.
	sweepBack = 24 * time.Hour
)

// Sweep asks for a look at the finished epics that changed: those marked in the outbox,
// and, by the scan, those whose mark was lost.
type Sweep struct {
	// Touched lists the tasks of every tenant that changed since then, the deleted ones too;
	// nil = no round starts by itself. A schedule from before may still run.
	Touched func(ctx context.Context, since time.Time) ([]*taskmodel.Task, error)
	Events  *Events
	// Filings finds the rounds whose filing waits, however old, and starts it again: a start
	// by the hub that was lost. Nil: none.
	Filings *Refile
}

// Run is the drain; switched off it does nothing.
func (s *Sweep) Run(ctx context.Context) error {
	if s.Touched == nil {
		return nil
	}
	return s.drain(ctx)
}

// Scan asks for the tasks changed within sweepBack; a tenant that fails holds up no other.
// A failed attempt is retried whole by Temporal.
func (s *Sweep) Scan(ctx context.Context) error {
	if s.Touched == nil {
		return nil
	}
	tasks, err := s.Touched(ctx, utc.Now().Add(-sweepBack))
	if err != nil { // the filings do not depend on that read
		return errors.Join(err, s.Filings.Run(ctx))
	}
	byTenant := map[string][]bson.ObjectID{}
	for _, t := range tasks {
		byTenant[t.TenantID] = append(byTenant[t.TenantID], withParent(t.ID, t.ParentTaskID)...)
	}
	var errs []error
	for id, ids := range byTenant {
		slices.SortFunc(ids, func(a, b bson.ObjectID) int { return slices.Compare(a[:], b[:]) })
		errs = append(errs, s.Events.Ask(tenant.Set(ctx, id), id, slices.Compact(ids), ""))
	}
	return errors.Join(append(errs, s.Filings.Run(ctx))...)
}

// SweepWorkflow runs one drain.
func SweepWorkflow(ctx workflow.Context) error { return onePass(ctx, sweepActivity) }

// ScanWorkflow runs one scan.
func ScanWorkflow(ctx workflow.Context) error { return onePass(ctx, scanActivity) }

func onePass(ctx workflow.Context, name string) error {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         &temporal.RetryPolicy{MaximumAttempts: 2, InitialInterval: 10 * time.Second},
	})
	return workflow.ExecuteActivity(ctx, name).Get(ctx, nil)
}
