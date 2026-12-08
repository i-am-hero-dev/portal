package storage

import (
	"strconv"
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

var _ runner.RunStorage = (*RunStorage)(nil)

// RunStorage implements runner.RunStorage on "agent_runs". Every filter
// carries the tenant: from the session (MustWithTenant) on owner paths,
// from the runner token's tenant on runner paths, from the workflow input
// in activities (no session there, so it is passed explicitly).
type RunStorage struct {
	coll *mongo.Collection
}

// NewRunStorage creates the storage.
func NewRunStorage(session *mg.Session) *RunStorage {
	return &RunStorage{coll: session.Collection("agent_runs")}
}

// Create inserts a run.
func (s *RunStorage) Create(ctx context.Context, r *model.Run) error {
	r.Live = model.IsLive(r.State)
	res, err := s.coll.InsertOne(ctx, r)
	if mongo.IsDuplicateKeyError(err) {
		return runner.ErrRunLive
	}
	if err != nil {
		return fmt.Errorf("insert run: %w", err)
	}
	if oid, ok := res.InsertedID.(bson.ObjectID); ok {
		r.ID = oid
	}
	return nil
}

// Get loads a run of the tenant.
func (s *RunStorage) Get(ctx context.Context, tenantID string, id bson.ObjectID) (*model.Run, error) {
	var r model.Run
	err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}}).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get run: %w", err)
	}
	return &r, nil
}

// ListByTask lists the session tenant's runs of a task, newest first.
func (s *RunStorage) ListByTask(ctx context.Context, taskID bson.ObjectID, limit int64) ([]*model.Run, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("find runs: %w", err)
	}
	out := []*model.Run{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode runs: %w", err)
	}
	return out, nil
}

// OldestQueued returns the tenant's oldest queued run that runnerID may
// take: not pinned, or pinned to it (a resume, HERO-159), and in one of the
// modes it can run (empty = any: runners before HERO-199 do not say).
func (s *RunStorage) OldestQueued(ctx context.Context, tenantID string, runnerID bson.ObjectID, modes []string) (*model.Run, error) {
	var r model.Run
	filter := bson.D{
		{Key: "tenantID", Value: tenantID},
		{Key: fieldState, Value: model.RunQueued},
		{Key: "$or", Value: bson.A{bson.D{{Key: "pinnedRunnerID", Value: nil}}, bson.D{{Key: "pinnedRunnerID", Value: runnerID}}}},
	}
	if len(modes) > 0 {
		filter = append(filter, bson.E{Key: "mode", Value: bson.D{{Key: "$in", Value: modes}}})
	}
	err := s.coll.FindOne(ctx, filter,
		options.FindOne().SetSort(bson.D{{Key: "createdAt", Value: 1}})).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find queued run: %w", err)
	}
	return &r, nil
}

// Lease moves a queued run to preparing for one runner. The state filter
// makes it atomic: of two runners polling at once, one wins.
func (s *RunStorage) Lease(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, runnerName string, at time.Time) (*model.Run, error) {
	var r model.Run
	err := s.coll.FindOneAndUpdate(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunQueued}},
		bson.D{{Key: "$set", Value: bson.D{
			{Key: fieldState, Value: model.RunPreparing},
			{Key: "runnerID", Value: runnerID},
			{Key: "runnerName", Value: runnerName},
			{Key: "updatedAt", Value: at},
			{Key: "lastBeatAt", Value: at},
			{Key: "confirmed", Value: false},
		}}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lease run: %w", err)
	}
	return &r, nil
}

// UpdateByRunner applies a runner's report to its own live run: only the
// runner that leased it can, and never after the run ended.
func (s *RunStorage) UpdateByRunner(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, set bson.D) (*model.Run, error) {
	var r model.Run
	err := s.coll.FindOneAndUpdate(ctx,
		bson.D{
			{Key: "_id", Value: id},
			{Key: "tenantID", Value: tenantID},
			{Key: "runnerID", Value: runnerID},
			{Key: "live", Value: true},
		},
		bson.D{{Key: "$set", Value: withLive(set)}},
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("update run: %w", err)
	}
	return &r, nil
}

// SetIfLive sets fields of a live run of tenantID; false when the run is
// already over (so a late deadline never overwrites "cleaned").
func (s *RunStorage) SetIfLive(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: "live", Value: true}},
		bson.D{{Key: "$set", Value: withLive(set)}})
	if err != nil {
		return false, fmt.Errorf("set run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// RequeueIfUnconfirmed applies set only while the run is still preparing,
// unconfirmed and leased by runnerID (HERO-180 review).
func (s *RunStorage) RequeueIfUnconfirmed(ctx context.Context, tenantID string, id bson.ObjectID, runnerID *bson.ObjectID, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunPreparing}, {Key: "confirmed", Value: false}, {Key: "runnerID", Value: runnerID}},
		bson.D{{Key: "$set", Value: withLive(set)}})
	if err != nil {
		return false, fmt.Errorf("requeue run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// SetIfQueued sets fields of a run only while it is still queued (nobody
// leased it): a cancel or a "not started" never hits a run that another
// runner took a moment ago (HERO-156 review).
func (s *RunStorage) SetIfQueued(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunQueued}},
		bson.D{{Key: "$set", Value: withLive(set)}})
	if err != nil {
		return false, fmt.Errorf("set queued run: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// LiveByRunner lists the session tenant's live runs of a runner: the ones
// it leased and the queued ones pinned to it (resume, take-over, default
// machine), which only it could ever take.
func (s *RunStorage) LiveByRunner(ctx context.Context, runnerID bson.ObjectID) ([]*model.Run, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: "live", Value: true}, {Key: "$or", Value: bson.A{
		bson.D{{Key: "runnerID", Value: runnerID}},
		bson.D{{Key: "pinnedRunnerID", Value: runnerID}},
	}}}))
	if err != nil {
		return nil, fmt.Errorf("find runner runs: %w", err)
	}
	out := []*model.Run{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode runner runs: %w", err)
	}
	return out, nil
}

// Waiting lists the session tenant's runs in state "waiting for you".
func (s *RunStorage) Waiting(ctx context.Context) ([]*model.Run, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldState, Value: model.RunWaiting}}),
		options.Find().SetSort(bson.D{{Key: "updatedAt", Value: 1}}).SetLimit(50))
	if err != nil {
		return nil, fmt.Errorf("find waiting runs: %w", err)
	}
	out := []*model.Run{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode waiting runs: %w", err)
	}
	return out, nil
}

// Push appends value to an array field of a run of tenantID.
func (s *RunStorage) Push(ctx context.Context, tenantID string, id bson.ObjectID, field, value string) error {
	if _, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}},
		bson.D{{Key: "$push", Value: bson.D{{Key: field, Value: value}}}}); err != nil {
		return fmt.Errorf("push %s: %w", field, err)
	}
	return nil
}

// PushCapped appends value to the list field only while it holds fewer than
// limit entries, in one update (two uploads at once cannot both take the
// last place). It reports whether the value went in.
func (s *RunStorage) PushCapped(ctx context.Context, tenantID string, id bson.ObjectID, field, value string, limit int) (bool, error) {
	res, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: field + "." + strconv.Itoa(limit-1), Value: bson.D{{Key: "$exists", Value: false}}}},
		bson.D{{Key: "$push", Value: bson.D{{Key: field, Value: value}}}})
	if err != nil {
		return false, fmt.Errorf("push %s: %w", field, err)
	}
	return res.ModifiedCount == 1, nil
}

// Pull removes value from the list field (a reserved place given back).
func (s *RunStorage) Pull(ctx context.Context, tenantID string, id bson.ObjectID, field, value string) error {
	if _, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}},
		bson.D{{Key: "$pull", Value: bson.D{{Key: field, Value: value}}}}); err != nil {
		return fmt.Errorf("pull %s: %w", field, err)
	}
	return nil
}

// ReplaceInList replaces the first entry equal to old in the list field
// with replacement (a file's raw name by the name it was stored under).
func (s *RunStorage) ReplaceInList(ctx context.Context, tenantID string, id bson.ObjectID, field, old, replacement string) error {
	if _, err := s.coll.UpdateOne(ctx,
		bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: field, Value: old}},
		bson.D{{Key: "$set", Value: bson.D{{Key: field + ".$", Value: replacement}}}}); err != nil {
		return fmt.Errorf("replace in %s: %w", field, err)
	}
	return nil
}

// Set sets fields of a run of tenantID whatever its state.
func (s *RunStorage) Set(ctx context.Context, tenantID string, id bson.ObjectID, set bson.D) error {
	if _, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}}, bson.D{{Key: "$set", Value: set}}); err != nil {
		return fmt.Errorf("set run: %w", err)
	}
	return nil
}

// EnsureIndexes: one live run per task (partial unique index), and the
// lease and listing lookups.
func (s *RunStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{
			Keys: bson.D{{Key: "taskID", Value: 1}},
			Options: options.Index().SetName("one_live_run_per_task").SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "live", Value: true}}),
		},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldState, Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "createdAt", Value: -1}}},
	})
	if err != nil {
		return fmt.Errorf("ensure run indexes: %w", err)
	}
	return nil
}

// fieldState is the run state field.
const fieldState = "state"

// withLive adds "live" to a $set that changes "state".
func withLive(set bson.D) bson.D {
	for _, e := range set {
		if e.Key == fieldState {
			if st, ok := e.Value.(string); ok {
				return append(set, bson.E{Key: "live", Value: model.IsLive(st)})
			}
		}
	}
	return set
}
