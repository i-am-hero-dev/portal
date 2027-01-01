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
	"iamhero.dev/pkg/mg"
)

// AddRun implements orchestrator.Store.
func (s *Mongo) AddRun(ctx context.Context, r *model.Run) error {
	_, err := s.runs.UpdateOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: r.RunID}}),
		bson.D{{Key: "$setOnInsert", Value: bson.D{
			{Key: fieldProject, Value: r.ProjectID}, {Key: "role", Value: r.Role}, {Key: fieldTaskKey, Value: r.TaskKey}, {Key: "taskID", Value: r.TaskID}, {Key: "at", Value: r.At}, {Key: "through", Value: r.Through}, {Key: "letters", Value: r.Letters}, {Key: fieldLog, Value: r.Log},
			{Key: fieldHost, Value: idOrNil(r.Session)}, {Key: "rules", Value: r.Rules}, {Key: "from", Value: r.From}, {Key: "fromUSD", Value: r.FromUSD},
		}}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("record orchestrator run: %w", err)
	}
	return nil
}

// DropRun implements orchestrator.Store.
func (s *Mongo) DropRun(ctx context.Context, runID bson.ObjectID) error {
	if _, err := s.runs.DeleteOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: runID}})); err != nil {
		return fmt.Errorf("forget orchestrator run: %w", err)
	}
	return nil
}

// SetReplaced implements orchestrator.Store.
func (s *Mongo) SetReplaced(ctx context.Context, runID bson.ObjectID, why string) error {
	first := bson.D{{Key: fieldRun, Value: runID}, {Key: "replaced", Value: nil}}
	if _, err := s.runs.UpdateOne(ctx, mg.MustWithTenant(ctx, first), bson.D{{Key: opSet, Value: bson.D{{Key: "replaced", Value: why}}}}); err != nil {
		return fmt.Errorf("store why an orchestrator session was replaced: %w", err)
	}
	return nil
}

// EndRun implements orchestrator.Store.
func (s *Mongo) EndRun(ctx context.Context, runID bson.ObjectID, at time.Time) (bson.ObjectID, bool, error) {
	ofRun := mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: runID}})
	ofSession := mg.MustWithTenant(ctx, bson.D{{Key: fieldHost, Value: runID}})
	for _, which := range []bson.D{ofRun, ofSession} {
		if _, err := s.runs.UpdateMany(ctx, append(which[:len(which):len(which)], bson.E{Key: fieldEnded, Value: nil}), bson.D{{Key: opSet, Value: bson.D{{Key: fieldEnded, Value: at}}}}); err != nil {
			return bson.ObjectID{}, false, fmt.Errorf("end orchestrator run: %w", err)
		}
	}
	return s.ProjectOf(ctx, runID)
}

// ProjectOf returns the project whose orchestrator answers for the run, false when
// none does.
func (s *Mongo) ProjectOf(ctx context.Context, runID bson.ObjectID) (bson.ObjectID, bool, error) {
	var r model.Run
	err := s.runs.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldRun, Value: runID}}), options.FindOne().SetProjection(noLog)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return bson.ObjectID{}, false, nil
	}
	if err != nil {
		return bson.ObjectID{}, false, fmt.Errorf("find the project of an orchestrator run: %w", err)
	}
	return r.ProjectID, true, nil
}

// Runs implements orchestrator.Store. A run recorded since then is not over or ended
// since then, so nothing asks for it by its start.
func (s *Mongo) Runs(ctx context.Context, projectID bson.ObjectID, since, ticks time.Time) ([]model.Run, error) {
	// Each read names its index. As one $or MongoDB chose for itself, and between two
	// indexes that looked the same in its trial it took the one over the whole history.
	// The runs that are not over come first: one that ends meanwhile is found again.
	reads := []struct {
		filter bson.D
		index  bson.D
	}{
		{ofProject(ctx, projectID, bson.E{Key: fieldEnded, Value: nil}), byEnd},
		{ofProject(ctx, projectID, bson.E{Key: fieldHost, Value: nil}, bson.E{Key: fieldEnded, Value: bson.D{{Key: opGte, Value: since}}}), byHostEnd},
		{ofProject(ctx, projectID, bson.E{Key: "at", Value: bson.D{{Key: opGte, Value: ticks}}}), byAt},
	}
	var out []model.Run
	place := map[bson.ObjectID]int{} // a run can be in several reads: the last one is the newest
	for _, read := range reads {
		cur, err := s.runs.Find(ctx, read.filter, options.Find().SetHint(read.index).SetProjection(bson.D{{Key: fieldLog, Value: 0}, {Key: fieldLeft, Value: 0}}))
		if err != nil {
			return nil, fmt.Errorf("find orchestrator runs: %w", err)
		}
		var runs []model.Run
		if err = cur.All(ctx, &runs); err != nil {
			return nil, fmt.Errorf("decode orchestrator runs: %w", err)
		}
		for i := range runs {
			if at, ok := place[runs[i].RunID]; ok {
				out[at] = runs[i]
				continue
			}
			place[runs[i].RunID] = len(out)
			out = append(out, runs[i])
		}
	}
	slices.SortFunc(out, func(a, b model.Run) int { return b.At.Compare(a.At) })
	return out, nil
}

// OwnRuns implements orchestrator.Store.
func (s *Mongo) OwnRuns(ctx context.Context, projectID bson.ObjectID, from, before time.Time, limit int) ([]model.Run, error) {
	cur, err := s.runs.Find(ctx, ofProject(ctx, projectID,
		bson.E{Key: "at", Value: bson.D{{Key: "$gte", Value: from}, {Key: "$lt", Value: before}}},
		bson.E{Key: "role", Value: model.RoleOrchestrator}, bson.E{Key: "through", Value: bson.D{{Key: "$gte", Value: from}}},
	), options.Find().SetSort(bson.D{{Key: "at", Value: -1}}).SetLimit(int64(limit)).SetProjection(noLog))
	if err != nil {
		return nil, fmt.Errorf("find own runs of the orchestrator: %w", err)
	}
	var out []model.Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode own runs of the orchestrator: %w", err)
	}
	return out, nil
}

// Carriers implements orchestrator.Store.
func (s *Mongo) Carriers(ctx context.Context, projectID bson.ObjectID, letters []bson.ObjectID) ([]model.Run, error) {
	cur, err := s.runs.Find(ctx, ofProject(ctx, projectID, bson.E{Key: "letters", Value: bson.D{{Key: "$in", Value: letters}}}),
		options.Find().SetProjection(bson.D{{Key: fieldRun, Value: 1}, {Key: "letters", Value: 1}, {Key: fieldHost, Value: 1}, {Key: "done", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find the runs that were given messages: %w", err)
	}
	var out []model.Run
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode the runs that were given messages: %w", err)
	}
	return out, nil
}

// LastRun implements orchestrator.Store.
func (s *Mongo) LastRun(ctx context.Context, projectID bson.ObjectID, role model.Role) (*model.Run, error) {
	var r model.Run
	err := s.runs.FindOne(ctx, ofProject(ctx, projectID, bson.E{Key: "role", Value: role}), options.FindOne().SetSort(bson.D{{Key: "at", Value: -1}}).SetProjection(noLog)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // never ran is an answer, not a failure
	}
	if err != nil {
		return nil, fmt.Errorf("find last orchestrator run: %w", err)
	}
	return &r, nil
}
