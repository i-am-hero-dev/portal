package testtrain

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// Plans keeps them in "test_plans", one document per task.
type Plans struct {
	col   *mongo.Collection
	tasks *taskstore.Revisions
}

// NewPlans creates the store.
func NewPlans(ses *mg.Session) *Plans {
	return &Plans{col: ses.Collection("test_plans"), tasks: taskstore.NewRevisions(ses)}
}

// EnsureIndexes: a train is found by its id, and those of a commit by the commit.
func (s *Plans) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.col, []mongo.IndexModel{
		{Keys: bson.D{{Key: "trains.id", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "trains.repo", Value: 1}, {Key: "trains.sha", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("ensure test plan indexes: %w", err)
	}
	return nil
}

func ofTask(tenantID string, taskID bson.ObjectID) bson.D {
	return bson.D{{Key: "_id", Value: taskID}, {Key: "tenantID", Value: tenantID}}
}

// Of loads the plan of a task, an empty one when it has none.
func (s *Plans) Of(ctx context.Context, tenantID string, taskID bson.ObjectID) (*Plan, error) {
	p, err := s.one(ctx, ofTask(tenantID, taskID))
	if errors.Is(err, ErrNoTrain) {
		return &Plan{TaskID: taskID, TenantID: tenantID}, nil
	}
	return p, err
}

// Train loads one with the plan it belongs to.
func (s *Plans) Train(ctx context.Context, tenantID string, id bson.ObjectID) (*Train, *Plan, error) {
	p, err := s.one(ctx, bson.D{{Key: "trains.id", Value: id}, {Key: "tenantID", Value: tenantID}})
	if err != nil {
		return nil, nil, err
	}
	i := slices.IndexFunc(p.Trains, func(t Train) bool { return t.ID == id })
	if i < 0 {
		return nil, nil, ErrNoTrain
	}
	return &p.Trains[i], p, nil
}

func (s *Plans) one(ctx context.Context, f bson.D) (*Plan, error) {
	var p Plan
	err := s.col.FindOne(ctx, f).Decode(&p)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoTrain
	}
	if err != nil {
		return nil, fmt.Errorf("load a plan of tests: %w", err)
	}
	return &p, nil
}

// Waiting lists the trains that count and belong to the commit of the job.
func (s *Plans) Waiting(ctx context.Context, j *Job) ([]Train, error) {
	cur, err := s.col.Find(ctx, bson.D{{Key: "tenantID", Value: j.TenantID}, {Key: "trains", Value: bson.D{{Key: "$elemMatch", Value: bson.D{{Key: "repo", Value: j.Repo}, {Key: "sha", Value: j.SHA}, {Key: "stale", Value: false}}}}}})
	if err != nil {
		return nil, fmt.Errorf("list test trains: %w", err)
	}
	var plans []Plan
	if err = cur.All(ctx, &plans); err != nil {
		return nil, fmt.Errorf("read test trains: %w", err)
	}
	var out []Train
	for i := range plans {
		for n := range plans[i].Trains {
			if t := &plans[i].Trains[n]; !t.Stale && t.Repo == j.Repo && t.SHA == j.SHA {
				out = append(out, *t)
			}
		}
	}
	return out, nil
}
