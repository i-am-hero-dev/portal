package embedding

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/search"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const (
	// relatedKept is how many related tasks are stored per task: more than
	// get_task shows, so some are left after the caller's areas filter.
	relatedKept = 10
	// relateBatch bounds one refresh run; the rest waits for the next run.
	relateBatch = 300
	// relatedMaxAge re-ranks every task's list at least daily, so tasks
	// added since show up as related to older ones.
	relatedMaxAge = 24 * time.Hour
)

// Relater keeps each task's related tasks on its vector document
// (taskEmbeddings: related, relatedScores, relatedAt), ranked in the
// waiter by search.RelatedHybrid over the tenant's tasks and vectors.
// get_task then reads the list in one query. It works across tenants like
// the Sweeper and stores every list under the tenant of its task.
type Relater struct {
	tasks, vectors *mongo.Collection
	model          string
}

// NewRelater wraps the tasks and taskEmbeddings collections.
func NewRelater(tasks, vectors *mongo.Collection, model string) *Relater {
	return &Relater{tasks: tasks, vectors: vectors, model: model}
}

// Refresh re-ranks the lists that are missing, older than their vector, or
// older than a day, at most relateBatch per run. It returns how many it
// stored.
func (r *Relater) Refresh(ctx context.Context) (int, error) {
	now := utc.Now()
	due := bson.D{{Key: "model", Value: r.model}, {Key: "$or", Value: bson.A{
		bson.D{{Key: "relatedAt", Value: bson.D{{Key: "$exists", Value: false}}}},
		bson.D{{Key: "relatedAt", Value: bson.D{{Key: "$lt", Value: now.Add(-relatedMaxAge)}}}},
		bson.D{{Key: "$expr", Value: bson.D{{Key: "$lt", Value: bson.A{"$relatedAt", "$updatedAt"}}}}},
	}}}
	cur, err := r.vectors.Find(ctx, due, options.Find().SetProjection(bson.D{{Key: "tenantID", Value: 1}}).SetLimit(relateBatch))
	if err != nil {
		return 0, fmt.Errorf("find due related lists: %w", err)
	}
	var rows []Vector
	if err := cur.All(ctx, &rows); err != nil {
		return 0, fmt.Errorf("decode due related lists: %w", err)
	}
	byTenant := map[string][]bson.ObjectID{}
	for i := range rows {
		byTenant[rows[i].TenantID] = append(byTenant[rows[i].TenantID], rows[i].TaskID)
	}
	done := 0
	for tid, ids := range byTenant {
		n, rerr := r.relateTenant(ctx, tid, ids, now)
		done += n
		if rerr != nil {
			return done, rerr
		}
	}
	return done, nil
}

// relateTenant ranks the lists of ids against the tenant's whole pool.
func (r *Relater) relateTenant(ctx context.Context, tenantID string, ids []bson.ObjectID, now time.Time) (int, error) {
	pool, err := r.tenantTasks(ctx, tenantID)
	if err != nil {
		return 0, err
	}
	vecs, err := NewStore(r.vectors).ByTenant(ctx, tenantID, r.model)
	if err != nil {
		return 0, err
	}
	byID := make(map[bson.ObjectID]*taskmodel.Task, len(pool))
	for _, t := range pool {
		byID[t.ID] = t
	}
	models := make([]mongo.WriteModel, 0, len(ids))
	for _, id := range ids {
		related, scores := []bson.ObjectID{}, []float64{}
		if t := byID[id]; t != nil { // a deleted task keeps an empty list
			for _, h := range search.RelatedHybrid(t, pool, vecs, relatedKept) {
				related = append(related, h.Task.ID)
				scores = append(scores, h.Score)
			}
		}
		models = append(models, mongo.NewUpdateOneModel().
			SetFilter(bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}}).
			SetUpdate(bson.D{{Key: "$set", Value: bson.D{
				{Key: "related", Value: related}, {Key: "relatedScores", Value: scores}, {Key: "relatedAt", Value: now},
			}}}))
	}
	if len(models) == 0 {
		return 0, nil
	}
	if _, err := r.vectors.BulkWrite(ctx, models); err != nil {
		return 0, fmt.Errorf("store related lists: %w", err)
	}
	return len(models), nil
}

// tenantTasks reads the fields the related ranking uses, deleted tasks out.
func (r *Relater) tenantTasks(ctx context.Context, tenantID string) ([]*taskmodel.Task, error) {
	proj := bson.D{
		{Key: "key", Value: 1}, {Key: "title", Value: 1}, {Key: "description", Value: 1}, {Key: "tags", Value: 1},
		{Key: "links", Value: 1}, {Key: "parentTaskID", Value: 1}, {Key: "status", Value: 1}, {Key: "updatedAt", Value: 1},
	}
	cur, err := r.tasks.Find(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "deletedAt", Value: nil}},
		options.Find().SetProjection(proj))
	if err != nil {
		return nil, fmt.Errorf("find tenant tasks: %w", err)
	}
	out := []*taskmodel.Task{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode tenant tasks: %w", err)
	}
	return out, nil
}
