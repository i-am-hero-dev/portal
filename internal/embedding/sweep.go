package embedding

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	embedtemporal "iamhero.dev/internal/embedding/temporal"
	taskmodel "iamhero.dev/internal/task/model"
)

// maxItemsPerWorkflow keeps one workflow input well under Temporal's 2 MB
// payload limit (≤1000 runes × 200 tasks); the rest goes in the next sweep.
const maxItemsPerWorkflow = 200

// Sweeper finds tasks whose vector is missing or stale, across all tenants.
// It runs only inside the waiter's sweep activity (no request, no session):
// that is why it reads the tasks collection without a tenant filter and
// groups the result by tenant itself; every vector is then stored under the
// tenant its task belongs to.
type Sweeper struct {
	tasks   *mongo.Collection
	vectors *mongo.Collection
	model   string
}

// NewSweeper wraps the tasks and taskEmbeddings collections.
func NewSweeper(tasks, vectors *mongo.Collection, model string) *Sweeper {
	return &Sweeper{tasks: tasks, vectors: vectors, model: model}
}

// Stale returns one workflow input per tenant with its stale tasks (at most
// maxItemsPerWorkflow each). Deleted tasks are skipped; closed ones are kept,
// so related tasks can point at earlier finished work.
func (s *Sweeper) Stale(ctx context.Context) ([]embedtemporal.Input, error) {
	have, err := s.hashes(ctx)
	if err != nil {
		return nil, err
	}
	cur, err := s.tasks.Find(ctx, bson.D{{Key: "deletedAt", Value: nil}},
		options.Find().SetProjection(bson.D{{Key: "tenantID", Value: 1}, {Key: "title", Value: 1}, {Key: "description", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find tasks: %w", err)
	}
	var tasks []taskmodel.Task
	if err := cur.All(ctx, &tasks); err != nil {
		return nil, fmt.Errorf("decode tasks: %w", err)
	}
	byTenant := map[string]*embedtemporal.Input{}
	var order []string
	for i := range tasks {
		t := &tasks[i]
		text := TaskText(t)
		hash := TextHash(s.model, text)
		if have[t.ID.Hex()] == hash || t.TenantID == "" {
			continue
		}
		in, ok := byTenant[t.TenantID]
		if !ok {
			in = &embedtemporal.Input{TenantID: t.TenantID, Model: s.model}
			byTenant[t.TenantID] = in
			order = append(order, t.TenantID)
		}
		if len(in.Items) < maxItemsPerWorkflow {
			in.Items = append(in.Items, embedtemporal.Item{TaskID: t.ID.Hex(), Hash: hash, Text: text})
		}
	}
	out := make([]embedtemporal.Input, 0, len(order))
	for _, tid := range order {
		out = append(out, *byTenant[tid])
	}
	return out, nil
}

// hashes maps task id hex to the hash of its stored vector (all tenants).
func (s *Sweeper) hashes(ctx context.Context) (map[string]string, error) {
	cur, err := s.vectors.Find(ctx, bson.D{}, options.Find().SetProjection(bson.D{{Key: "hash", Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("find vector hashes: %w", err)
	}
	var rows []struct {
		ID   bson.ObjectID `bson:"_id"`
		Hash string        `bson:"hash"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode vector hashes: %w", err)
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		out[r.ID.Hex()] = r.Hash
	}
	return out, nil
}
