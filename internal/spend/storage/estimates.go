package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/spend"
	"iamhero.dev/internal/spend/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

const (
	estimatesCollection = "spend_estimates"
	fieldTier           = "tier"
	fieldHistory        = "tier.history"
	fieldCountedAt      = "countedAt"
)

var (
	_ spend.EstimateStore  = (*EstimateStorage)(nil)
	_ spend.EstimateReader = (*EstimateStorage)(nil)
)

// EstimateStorage keeps one row per project and tier.
type EstimateStorage struct {
	estimates, tasks *mongo.Collection
}

// NewEstimateStorage creates the storage.
func NewEstimateStorage(s *mg.Session) *EstimateStorage {
	return &EstimateStorage{estimates: s.Collection(estimatesCollection), tasks: s.Collection("tasks")}
}

// EnsureIndexes: one row per project and tier, and the done tasks with a tier.
func (s *EstimateStorage) EnsureIndexes(ctx context.Context) error {
	if _, err := mg.EnsureIndexes(ctx, s.estimates, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}, {Key: fieldTier, Value: 1}}, Options: options.Index().SetUnique(true)},
	}); err != nil {
		return fmt.Errorf("ensure spend estimate indexes: %w", err)
	}
	if _, err := mg.EnsureIndexes(ctx, s.tasks, []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProject, Value: 1}},
		Options: options.Index().SetName("done_with_tier").SetPartialFilterExpression(doneWithTier()),
	}}); err != nil {
		return fmt.Errorf("ensure index of done tasks with a tier: %w", err)
	}
	return nil
}

func doneWithTier() bson.D {
	return bson.D{{Key: "status", Value: taskmodel.StatusDone}, {Key: fieldHistory, Value: bson.D{{Key: "$exists", Value: true}}}}
}

// ProjectsWithTiers implements spend.EstimateStore. It reads all tenants: the
// waiter counts for the whole installation.
func (s *EstimateStorage) ProjectsWithTiers(ctx context.Context) ([]spend.ProjectRef, error) {
	cur, err := s.tasks.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: doneWithTier()}},
		{{Key: "$group", Value: bson.D{{Key: "_id", Value: bson.D{{Key: "tenantID", Value: "$tenantID"}, {Key: fieldProject, Value: "$" + fieldProject}}}}}},
		{{Key: "$replaceRoot", Value: bson.D{{Key: "newRoot", Value: "$_id"}}}},
	})
	if err != nil {
		return nil, fmt.Errorf("find projects with tiers: %w", err)
	}
	var out []spend.ProjectRef
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode projects with tiers: %w", err)
	}
	return out, nil
}

// ClosedTasks implements spend.EstimateStore. Deleted tasks are left out.
func (s *EstimateStorage) ClosedTasks(ctx context.Context, projectID bson.ObjectID) ([]model.ClosedTask, error) {
	filter := append(doneWithTier(), bson.E{Key: fieldProject, Value: projectID}, bson.E{Key: "deletedAt", Value: nil})
	proj := bson.D{
		{Key: "key", Value: 1}, {Key: "title", Value: 1}, {Key: "completedAt", Value: 1},
		{Key: fieldHistory, Value: 1}, {Key: "tier.actual.shas", Value: 1}, {Key: "claimLog.byType", Value: 1},
	}
	cur, err := s.tasks.Find(ctx, mg.MustWithTenant(ctx, filter), options.Find().SetProjection(proj))
	if err != nil {
		return nil, fmt.Errorf("find closed tasks: %w", err)
	}
	var tasks []*taskmodel.Task
	if err := cur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode closed tasks: %w", err)
	}
	out := make([]model.ClosedTask, 0, len(tasks))
	for _, t := range tasks {
		if t.CompletedAt == nil || t.Tier == nil {
			continue
		}
		c := model.ClosedTask{DoneTask: model.DoneTask{ID: t.ID, Key: t.Key, Title: t.Title, DoneAt: *t.CompletedAt}}
		c.Tiers, c.Version = tasktier.AtClose(t.Tier.History, *t.CompletedAt)
		c.AgentWorked = len(t.Tier.Actual.SHAs) > 0
		for i := range t.ClaimLog {
			c.AgentWorked = c.AgentWorked || t.ClaimLog[i].ByType == string(actor.TypeAgent)
		}
		out = append(out, c)
	}
	return out, nil
}

// Put implements spend.EstimateStore.
func (s *EstimateStorage) Put(ctx context.Context, estimates []model.Estimate) error {
	if len(estimates) == 0 {
		return nil
	}
	writes := make([]mongo.WriteModel, len(estimates))
	for i := range estimates {
		e := &estimates[i]
		writes[i] = mongo.NewUpdateOneModel().SetUpsert(true).
			SetFilter(mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: e.ProjectID}, {Key: fieldTier, Value: e.Tier}})).
			SetUpdate(bson.D{{Key: "$set", Value: e}})
	}
	if _, err := s.estimates.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(false)); err != nil {
		return fmt.Errorf("write spend estimates: %w", err)
	}
	return nil
}

// DropBefore implements spend.EstimateStore.
func (s *EstimateStorage) DropBefore(ctx context.Context, at time.Time, keep []bson.ObjectID) error {
	old := bson.D{{Key: fieldCountedAt, Value: bson.D{{Key: "$lt", Value: at}}}}
	if len(keep) > 0 {
		old = append(old, bson.E{Key: fieldProject, Value: bson.D{{Key: "$nin", Value: keep}}})
	}
	if _, err := s.estimates.DeleteMany(ctx, old); err != nil {
		return fmt.Errorf("drop old spend estimates: %w", err)
	}
	return nil
}

// Estimates implements spend.EstimateReader: one query.
func (s *EstimateStorage) Estimates(ctx context.Context, projectID bson.ObjectID, tiers []string, tasks int) ([]model.Estimate, error) {
	if len(tiers) == 0 {
		return nil, nil
	}
	if tenant.Get(ctx) == "" {
		return nil, errors.New("spend estimates: no tenant")
	}
	cur, err := s.estimates.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldProject, Value: projectID}, {Key: fieldTier, Value: bson.D{{Key: "$in", Value: tiers}}}}),
		options.Find().SetProjection(bson.D{{Key: "tasks", Value: bson.D{{Key: "$slice", Value: tasks}}}}))
	if err != nil {
		return nil, fmt.Errorf("find spend estimates: %w", err)
	}
	var rows []model.Estimate
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode spend estimates: %w", err)
	}
	out := make([]model.Estimate, len(tiers))
	for i, tier := range tiers {
		out[i] = model.Estimate{ProjectID: projectID, Tier: tier}
		for j := range rows {
			if rows[j].Tier == tier {
				out[i] = rows[j]
			}
		}
	}
	return out, nil
}
