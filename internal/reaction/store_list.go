package reaction

import (
	"context"
	"fmt"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/tasktier"
)

// maxReplaced bounds how many replaced records ByTask returns.
const maxReplaced = 50

// ByTask lists the task's records, newest first: every current one, because it
// may hold the task however old it is, and the newest of the replaced ones. It
// is one read, so a record that becomes current meanwhile is not missed.
func (s *Store) ByTask(ctx context.Context, taskID bson.ObjectID) ([]Record, error) {
	all, err := s.list(ctx, bson.D{{Key: "taskID", Value: taskID}}, options.Find())
	if err != nil {
		return nil, err
	}
	replaced := 0
	return slices.DeleteFunc(all, func(r Record) bool {
		if !r.Stale || r.Verdict != nil && r.Verdict.Decides() { // a verdict counts however old
			return false
		}
		replaced++
		return replaced > maxReplaced
	}), nil
}

// AtWork lists the replaced records of the task whose last reviewer was not stopped yet,
// however many newer ones there are.
func (s *Store) AtWork(ctx context.Context, taskID bson.ObjectID) ([]Record, error) {
	all, err := s.list(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: "stale", Value: true}, {Key: fieldState, Value: StateRequested}, {Key: "attempts", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "problem", Value: bson.D{{Key: "$exists", Value: false}}},
	}}}}}, options.Find())
	return slices.DeleteFunc(all, func(r Record) bool { return !r.stopping() }), err
}

// BackStands: a review that counts sent the current work back, and has no ok since.
func (s *Store) BackStands(ctx context.Context, taskID bson.ObjectID) (bool, error) {
	all, err := s.list(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: fieldState, Value: StateBack}, {Key: "verdict.foreign", Value: bson.D{{Key: "$ne", Value: true}}}}, options.Find().SetProjection(bson.D{{Key: "verdict", Value: 0}}))
	return slices.ContainsFunc(all, func(r Record) bool { return !r.Stale && r.Holds != tasktier.HoldsNone }), err
}

// Requests lists the records of the task that a session was asked for, newest first
// and without their verdicts. All of them: a verdict whose request is not found would count as an
// ordinary review and move the task.
func (s *Store) Requests(ctx context.Context, taskID bson.ObjectID) ([]Record, error) {
	return s.list(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: "$or", Value: bson.A{
		bson.D{{Key: "attempts.session", Value: bson.D{{Key: "$gt", Value: ""}}}}, bson.D{{Key: fieldEarlier + ".session", Value: bson.D{{Key: "$gt", Value: ""}}}},
	}}},
		options.Find().SetProjection(bson.D{{Key: "verdict", Value: 0}}))
}

func (s *Store) list(ctx context.Context, f bson.D, o *options.FindOptionsBuilder) ([]Record, error) {
	f, err := scoped(ctx, f)
	if err != nil {
		return nil, err
	}
	cur, err := s.col.Find(ctx, f, o.SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}))
	if err != nil {
		return nil, fmt.Errorf("find review records: %w", err)
	}
	var out []Record
	if err = cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode review records: %w", err)
	}
	return out, nil
}
