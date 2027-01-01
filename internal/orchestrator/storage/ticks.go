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

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

const (
	fieldHost     = "session"
	fieldLeft     = "state" // what a tick left for the next one
	fieldRunState = "state" // of a run of the runner domain
)

func idOrNil(id bson.ObjectID) any {
	if id.IsZero() {
		return nil
	}
	return id
}

// EndTick implements orchestrator.Store.
func (s *Mongo) EndTick(ctx context.Context, r *model.Run) (bool, error) {
	res, err := s.runs.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: r.RunID}, {Key: "done", Value: bson.D{{Key: "$ne", Value: true}}}}), bson.D{{Key: opSet, Value: bson.D{
		{Key: fieldEnded, Value: r.EndedAt}, {Key: "done", Value: true}, {Key: "to", Value: r.To}, {Key: "usd", Value: r.USD}, {Key: fieldLeft, Value: r.State},
	}}})
	if err != nil {
		return false, fmt.Errorf("end a tick of the orchestrator: %w", err)
	}
	return res.ModifiedCount == 1, nil
}

// TickCost implements orchestrator.Store.
func (s *Mongo) TickCost(ctx context.Context, runID bson.ObjectID) (float64, error) {
	var r model.Run
	err := s.runs.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: runID}}), options.FindOne().SetProjection(bson.D{{Key: "fromUSD", Value: 1}})).Decode(&r)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return 0, fmt.Errorf("find the price before a tick: %w", err)
	}
	return r.FromUSD, nil
}

// LastState implements orchestrator.Store.
func (s *Mongo) LastState(ctx context.Context, projectID bson.ObjectID, since time.Time) (*model.Run, error) {
	var r model.Run
	err := s.runs.FindOne(ctx, ofProject(ctx, projectID,
		bson.E{Key: "role", Value: model.RoleOrchestrator}, bson.E{Key: "at", Value: bson.D{{Key: opGte, Value: since}}}, bson.E{Key: fieldLeft, Value: bson.D{{Key: "$gt", Value: ""}}},
	), options.FindOne().SetSort(bson.D{{Key: "at", Value: -1}, {Key: fieldRun, Value: -1}}).SetProjection(noLog)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // nothing was left is an answer, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("find what the orchestrator left for its next tick: %w", err)
	}
	return &r, nil
}

// Handled implements orchestrator.Events. A tick is handled when its turn ended
// well, any other when its run says so.
func (e *Events) Handled(ctx context.Context, runIDs []bson.ObjectID) ([]bson.ObjectID, error) {
	own, err := find[model.Run](ctx, e.own, bson.D{{Key: fieldRun, Value: bson.D{{Key: opIn, Value: runIDs}}}}, fieldRun, fieldHost, "done")
	if err != nil {
		return nil, err
	}
	rows, err := find[runnermodel.Run](ctx, e.agentRuns, bson.D{
		{Key: fieldID, Value: bson.D{{Key: opIn, Value: model.Hosts(own)}}},
		{Key: opOr, Value: bson.A{
			bson.D{{Key: "exitCode", Value: 0}},
			bson.D{{Key: "cancelRequested", Value: true}, {Key: runnermodel.TimedOutField, Value: bson.D{{Key: "$ne", Value: true}}}},
			bson.D{{Key: fieldRunState, Value: runnermodel.RunCancelled}},
		}},
	}, fieldID)
	if err != nil {
		return nil, err
	}
	var out []bson.ObjectID
	for i := range own {
		r := &own[i]
		if r.Done || slices.ContainsFunc(rows, func(h runnermodel.Run) bool { return h.ID == r.Host() }) { //nolint:gocritic // a few ids
			out = append(out, r.RunID)
		}
	}
	return out, nil
}

// Finished implements orchestrator.Events.
func (e *Events) Finished(ctx context.Context, runIDs []bson.ObjectID) ([]bson.ObjectID, error) {
	rows, err := find[runnermodel.Run](ctx, e.agentRuns, bson.D{{Key: fieldID, Value: bson.D{{Key: opIn, Value: runIDs}}}, {Key: "exitCode", Value: 0}}, fieldID)
	if err != nil {
		return nil, err
	}
	out := make([]bson.ObjectID, len(rows))
	for i := range rows {
		out[i] = rows[i].ID
	}
	return out, nil
}

// wasTold: a run of the project that read the events past a moment named the session for this
// reason, and finished.
func (e *Events) wasTold(ctx context.Context, projectID bson.ObjectID, kind model.EventKind, sessionID string, after time.Time) (bool, error) {
	return e.toldSince(ctx, projectID, after, bson.D{{Key: "kind", Value: kind}, {Key: "who", Value: sessionID}})
}
