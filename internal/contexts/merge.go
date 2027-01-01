package contexts

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// TasksCollection is where task tags live; merges rewrite them in place.
const TasksCollection = "tasks"

// Retag moves the plain tag from to into on every task of the tenant, then
// deletes the context from. into nil only removes the tag (a tag the owner
// dropped, e.g. p-x1). A task that already carries into gets no second copy.
// Idempotent: a second run finds nothing to move. It works on raw
// collections so the seed migration (no session, many tenants) reuses it.
func Retag(ctx context.Context, tasks Tasks, ctxs Rows, tenantID, from string, into *taskmodel.TagPair) (int64, error) {
	// A save that read the task before this must not write its old search words.
	nextRev := bson.E{Key: "$inc", Value: bson.D{{Key: taskmodel.FieldRev, Value: 1}}}
	plain := bson.D{{Key: "key", Value: from}, {Key: "value", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}}}
	filter := bson.D{{Key: "tenantID", Value: tenantID}, {Key: "tags", Value: bson.D{{Key: "$elemMatch", Value: plain}}}}
	if into != nil {
		// Two updates: Mongo refuses $addToSet and $pull on one field at once.
		tag := bson.D{{Key: "key", Value: into.Key}}
		if into.Value != "" {
			tag = append(tag, bson.E{Key: "value", Value: into.Value})
		}
		if _, err := tasks.UpdateMany(ctx, filter, bson.D{{Key: "$addToSet", Value: bson.D{{Key: "tags", Value: tag}}}, nextRev}); err != nil {
			return 0, fmt.Errorf("add tag %s: %w", into.Key, err)
		}
	}
	res, err := tasks.UpdateMany(ctx, filter, bson.D{{Key: "$pull", Value: bson.D{{Key: "tags", Value: plain}}}, nextRev})
	if err != nil {
		return 0, fmt.Errorf("remove tag %s: %w", from, err)
	}
	if _, err := ctxs.DeleteOne(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "name", Value: from}}); err != nil {
		return 0, fmt.Errorf("delete context %s: %w", from, err)
	}
	return res.ModifiedCount, nil
}

// Merge folds context from into context into for the caller's tenant: every
// task tagged from is tagged into instead and from is deleted. Both must be
// registered contexts.
func (s *Service) Merge(ctx context.Context, tenantID, from, into string) (int64, error) {
	if err := denyScoped(ctx); err != nil {
		return 0, err
	}
	if s.tasks == nil {
		return 0, fmt.Errorf("contexts: merge needs the tasks collection (WithTasks)")
	}
	if from == into {
		return 0, errx.Validation("from and into are the same context")
	}
	for _, n := range []string{from, into} {
		if ok, err := s.Exists(ctx, n); err != nil {
			return 0, err
		} else if !ok {
			return 0, errx.NotFound("no context " + n + ": list_contexts shows the existing ones")
		}
	}
	n, err := Retag(ctx, s.tasks, s.rows, tenantID, from, &taskmodel.TagPair{Key: into})
	if err == nil && s.notify != nil {
		s.notify(tenantID)
	}
	return n, err
}

// WithTasks gives the service the tasks collection merges rewrite.
func (s *Service) WithTasks(c *mongo.Collection) *Service {
	s.tasks = nil
	if c != nil { // a nil pointer in the interface would not read as missing
		s.tasks = c
	}
	return s
}
