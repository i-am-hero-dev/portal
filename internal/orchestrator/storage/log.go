package storage

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

const (
	fieldLog     = "log"
	fieldLogOpen = "log.open"
)

// noLog leaves the log out of a list of runs: a month of them is read to know
// what the orchestrator does now.
var noLog = bson.D{{Key: fieldLog, Value: 0}}

// OpenLogs implements orchestrator.Store.
func (s *Mongo) OpenLogs(ctx context.Context, limit int) ([]orchestrator.OpenLog, error) {
	cur, err := s.runs.Find(ctx, bson.D{{Key: fieldLogOpen, Value: true}}, options.Find().SetSort(bson.D{{Key: "at", Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find the open logs of orchestrator runs: %w", err)
	}
	var out []orchestrator.OpenLog
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the open logs of orchestrator runs: %w", err)
	}
	return out, nil
}

// SetSteps implements orchestrator.Store. A closed log is left as it is: a slow
// reader that began before the end of the run must not open it again.
func (s *Mongo) SetSteps(ctx context.Context, runID bson.ObjectID, l *model.Log) error {
	_, err := s.runs.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: runID}, {Key: fieldLogOpen, Value: true}}), bson.D{{Key: opSet, Value: bson.D{
		{Key: "log.steps", Value: l.Steps}, {Key: "log.stepCount", Value: l.StepCount}, {Key: "log.tools", Value: l.Tools}, {Key: "log.refused", Value: l.Refused}, {Key: fieldLogOpen, Value: l.Open}, {Key: "log.partial", Value: l.Partial}, {Key: "log.missed", Value: l.Missed}, {Key: "log.missedComments", Value: l.MissedComments},
	}}})
	if err != nil {
		return fmt.Errorf("store the steps of an orchestrator run: %w", err)
	}
	return nil
}

// RunLog implements orchestrator.Store.
func (s *Mongo) RunLog(ctx context.Context, runID bson.ObjectID) (*model.Log, error) {
	var r model.Run
	err := s.runs.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: runID}}),
		options.FindOne().SetProjection(bson.D{{Key: "log.woke", Value: 1}, {Key: "log.reasonCount", Value: 1}})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // no log is an answer, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("find what woke an orchestrator run: %w", err)
	}
	return r.Log, nil
}

// LoggedRuns implements orchestrator.Store.
func (s *Mongo) LoggedRuns(ctx context.Context, projectID bson.ObjectID, since time.Time, before orchestrator.RunCursor, limit int) ([]model.Run, error) {
	filter := ofProject(ctx, projectID, bson.E{Key: "role", Value: model.RoleOrchestrator})
	var at bson.D
	if !since.IsZero() {
		at = append(at, bson.E{Key: opGte, Value: since})
	}
	if !before.IsZero() {
		at = append(at, bson.E{Key: "$lte", Value: before.At})
		filter = append(filter, bson.E{Key: opOr, Value: bson.A{
			bson.D{{Key: "at", Value: bson.D{{Key: "$lt", Value: before.At}}}},
			bson.D{{Key: "at", Value: before.At}, {Key: fieldRun, Value: bson.D{{Key: "$lt", Value: before.RunID}}}},
		}})
	}
	if at != nil {
		filter = append(filter, bson.E{Key: "at", Value: at})
	}
	cur, err := s.runs.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "at", Value: -1}, {Key: fieldRun, Value: -1}}).SetLimit(int64(limit)))
	if err != nil {
		return nil, fmt.Errorf("find the log of the orchestrator: %w", err)
	}
	var out []model.Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the log of the orchestrator: %w", err)
	}
	return out, nil
}

// OwnRun implements orchestrator.Store.
func (s *Mongo) OwnRun(ctx context.Context, projectID, runID bson.ObjectID) (*model.Run, error) {
	var r model.Run
	err := s.runs.FindOne(ctx, ofProject(ctx, projectID, bson.E{Key: fieldRun, Value: runID}, bson.E{Key: "role", Value: model.RoleOrchestrator})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, orchestrator.ErrNoRun
	}
	if err != nil {
		return nil, fmt.Errorf("find a run of the orchestrator: %w", err)
	}
	return &r, nil
}

// Results implements orchestrator.RunFacts.
func (f *Facts) Results(ctx context.Context, runIDs []bson.ObjectID) (map[bson.ObjectID]orchestrator.Result, error) {
	runs, err := find[runnermodel.Run](ctx, f.runs, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: runIDs}}}},
		slices.Concat(costFields, []string{"reason", "hosted.models", "tenantID", "ownerID"})...)
	if err != nil {
		return nil, err
	}
	me := actor.OwnerOr(ctx, tenant.MustGet(ctx))
	out := make(map[bson.ObjectID]orchestrator.Result, len(runs))
	for i := range runs {
		r := &runs[i]
		c := r.Cost()
		res := orchestrator.Result{Live: r.Live, USD: c.USD, Floor: c.Unknown > 0 && !r.Live, Models: r.Hosted.Models, Mine: r.Owner() == me}
		if r.State == runnermodel.RunFailed {
			res.Failed = r.Reason
			if res.Failed == "" {
				res.Failed = "no reason was given"
			}
		}
		out[r.ID] = res
	}
	return out, nil
}
