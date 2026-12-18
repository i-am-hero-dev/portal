package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/admin/model"
	bmodel "iamhero.dev/internal/billing/model"
)

// addPlanAndTasks fills the plan and the task count of each listed user with
// two queries for the whole page (not one per row). A user with no
// subscription, or one with an empty plan, is free: the same answer the
// billing service gives.
func (m *Mongo) addPlanAndTasks(ctx context.Context, users []model.User) error {
	if len(users) == 0 {
		return nil
	}
	ids := make([]string, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	plans, err := m.plansOf(ctx, ids)
	if err != nil {
		return err
	}
	tasks, err := m.taskCounts(ctx, ids)
	if err != nil {
		return err
	}
	for i := range users {
		if p, ok := plans[users[i].ID]; ok && p != "" {
			users[i].Plan = p
		}
		users[i].Tasks = tasks[users[i].ID]
	}
	return nil
}

// plansOf reads the plan of each tenant id from the subscriptions.
func (m *Mongo) plansOf(ctx context.Context, tenantIDs []string) (map[string]bmodel.Plan, error) {
	cur, err := m.subscriptions.Find(ctx, bson.D{{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}}})
	if err != nil {
		return nil, fmt.Errorf("admin users: find plans: %w", err)
	}
	var rows []struct {
		TenantID string      `bson:"tenantID"`
		Plan     bmodel.Plan `bson:"plan"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("admin users: read plans: %w", err)
	}
	out := make(map[string]bmodel.Plan, len(rows))
	for _, r := range rows {
		out[r.TenantID] = r.Plan
	}
	return out, nil
}

// taskCounts counts live (not deleted) tasks per tenant id in one aggregate.
func (m *Mongo) taskCounts(ctx context.Context, tenantIDs []string) (map[string]int64, error) {
	cur, err := m.tasks.Aggregate(ctx, bson.A{
		bson.D{{Key: "$match", Value: bson.D{
			{Key: "tenantID", Value: bson.D{{Key: "$in", Value: tenantIDs}}},
			notSet("deletedAt"),
		}}},
		bson.D{{Key: "$group", Value: bson.D{{Key: "_id", Value: "$tenantID"}, {Key: "n", Value: bson.D{{Key: "$sum", Value: 1}}}}}},
	})
	if err != nil {
		return nil, fmt.Errorf("admin users: count tasks: %w", err)
	}
	var rows []struct {
		ID string `bson:"_id"`
		N  int64  `bson:"n"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("admin users: read task counts: %w", err)
	}
	out := make(map[string]int64, len(rows))
	for _, r := range rows {
		out[r.ID] = r.N
	}
	return out, nil
}
