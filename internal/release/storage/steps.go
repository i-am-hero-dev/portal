package storage

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ release.Steps = (*Steps)(nil)

// Steps keeps how checks, builds and deploys ended in "release_steps".
type Steps struct{ coll *mongo.Collection }

// NewSteps creates the storage.
func NewSteps(ses *mg.Session) *Steps { return &Steps{coll: ses.Collection("release_steps")} }

// EnsureIndexes: one step of a name per commit; the new ones of a project, for the
// orchestrator; the last one of a name, for the card; old ones go.
func (s *Steps) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "sha", Value: 1}, {Key: "name", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "seenAt", Value: -1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: "name", Value: 1}, {Key: "at", Value: -1}}},
		{Keys: bson.D{{Key: "seenAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(int32(model.StepsKept.Seconds()))},
	}); err != nil {
		return fmt.Errorf("release step indexes: %w", err)
	}
	return nil
}

// Save implements release.Steps.
func (s *Steps) Save(ctx context.Context, st *model.Step) error {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldProject, Value: st.ProjectID}, {Key: "sha", Value: st.SHA}, {Key: "name", Value: st.Name},
		{Key: "at", Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gte", Value: st.At}}}}},
	})
	set := bson.D{{Key: opSet, Value: bson.D{
		{Key: "failed", Value: st.Failed}, {Key: "failedBefore", Value: st.Before}, {Key: "tagGone", Value: st.TagGone}, {Key: "conclusion", Value: st.Conclusion}, {Key: "url", Value: st.URL},
		{Key: "keys", Value: st.Keys}, {Key: "at", Value: st.At}, {Key: "seenAt", Value: st.SeenAt},
		{Key: "log", Value: st.Log}, {Key: "failures", Value: st.Failures}, {Key: "moreFailures", Value: st.More},
	}}}
	_, err := s.coll.UpdateOne(ctx, filter, set, options.UpdateOne().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		// Either a newer run is stored, or an older one came in at the same moment.
		_, err = s.coll.UpdateOne(ctx, filter, set)
	}
	if err != nil {
		return fmt.Errorf("save release step: %w", err)
	}
	return nil
}

// LogRead implements release.Steps.
func (s *Steps) LogRead(ctx context.Context, st *model.Step, now time.Time) error {
	if tenant.Get(ctx) == "" { // it is called by an activity, where a panic is no answer
		return errx.Unauthorized("no tenant in the context")
	}
	filter := mg.WithTenant(ctx, bson.D{
		{Key: fieldProject, Value: st.ProjectID}, {Key: "sha", Value: st.SHA}, {Key: "name", Value: st.Name},
		{Key: "at", Value: st.At}, {Key: "log", Value: model.LogReading},
	})
	_, err := s.coll.UpdateOne(ctx, filter, bson.D{
		{Key: opSet, Value: bson.D{{Key: "log", Value: st.Log}, {Key: "failures", Value: st.Failures}, {Key: "moreFailures", Value: st.More}}},
		{Key: "$min", Value: bson.D{{Key: "seenAt", Value: now}}}, // one that was told already is not told again
	})
	if err != nil {
		return fmt.Errorf("save what failed in a job: %w", err)
	}
	return nil
}

// Of implements release.Steps.
func (s *Steps) Of(ctx context.Context, projectID bson.ObjectID, sha string) ([]model.Step, error) {
	steps, err := s.find(ctx, bson.D{{Key: fieldProject, Value: projectID}, {Key: "sha", Value: sha}}, 0)
	slices.Reverse(steps)
	return steps, err
}

// Last implements release.Steps.
func (s *Steps) Last(ctx context.Context, projectID bson.ObjectID, name string) (*model.Step, error) {
	steps, err := s.find(ctx, bson.D{{Key: fieldProject, Value: projectID}, {Key: "name", Value: name}}, 1)
	if err != nil || len(steps) == 0 {
		return nil, err
	}
	return &steps[0], nil
}

// Since implements release.Steps.
func (s *Steps) Since(ctx context.Context, projectID bson.ObjectID, name string, at time.Time) ([]model.Step, error) {
	return s.find(ctx, bson.D{{Key: fieldProject, Value: projectID}, {Key: "name", Value: name}, {Key: "at", Value: bson.D{{Key: "$gt", Value: at}}}}, 0)
}

// find returns steps, the one that ended last first; limit 0 = all.
func (s *Steps) find(ctx context.Context, filter bson.D, limit int64) ([]model.Step, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, filter), options.Find().SetSort(bson.D{{Key: "at", Value: -1}}).SetLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("find release steps: %w", err)
	}
	var out []model.Step
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode release steps: %w", err)
	}
	return out, nil
}
