package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// estimateBatch is how many tasks are priced at once: the run reader takes a
// limited number of runs for one call.
const estimateBatch = 100

// Estimator counts what the done tasks of each tier of each project cost.
type Estimator struct {
	store  spend.EstimateStore
	totals spend.TotalReader
	now    func() time.Time
}

// NewEstimator creates the estimator.
func NewEstimator(store spend.EstimateStore, totals spend.TotalReader) *Estimator {
	return &Estimator{store: store, totals: totals, now: utc.Now}
}

// Run counts every project again; beat is called after each batch. A project
// that fails keeps its last estimates and does not stop the others.
func (e *Estimator) Run(ctx context.Context, beat func()) error {
	started := e.now().Truncate(time.Millisecond) // as the database keeps it
	projects, err := e.store.ProjectsWithTiers(ctx)
	if err != nil {
		return err
	}
	var failed []error
	var keep []bson.ObjectID
	for _, p := range projects {
		if err := e.project(tenant.Set(ctx, p.TenantID), p.ProjectID, started, beat); err != nil {
			failed = append(failed, fmt.Errorf("estimate project %s: %w", p.ProjectID.Hex(), err))
			keep = append(keep, p.ProjectID)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	// What this pass did not write has no done task any more, unless its project failed.
	return errors.Join(append(failed, e.store.DropBefore(ctx, started, keep))...)
}

func (e *Estimator) project(ctx context.Context, id bson.ObjectID, at time.Time, beat func()) error {
	tasks, err := e.store.ClosedTasks(ctx, id)
	if err != nil {
		return err
	}
	totals := make(map[bson.ObjectID]model.Total, len(tasks))
	for from := 0; from < len(tasks); from += estimateBatch {
		part := tasks[from:min(from+estimateBatch, len(tasks))]
		ids := make([]bson.ObjectID, len(part))
		for i := range part {
			ids[i] = part[i].ID
		}
		some, err := e.totals.Totals(ctx, ids)
		if err != nil {
			return err
		}
		maps.Copy(totals, some)
		beat()
	}
	estimates := model.NewEstimates(id, tasks, totals)
	for i := range estimates {
		estimates[i].CountedAt = at
	}
	return e.store.Put(ctx, estimates)
}
