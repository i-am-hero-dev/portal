package storage

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ runner.RunStorage = (*RunStorage)(nil)

// RunStorage implements runner.RunStorage on "agent_runs". Every filter
// carries the tenant: from the session (MustWithTenant) on owner paths,
// from the runner token's tenant on runner paths, from the workflow input
// in activities (no session there, so it is passed explicitly).
type RunStorage struct {
	coll  *mongo.Collection
	tasks *mongo.Collection // read for the priority that ranks a queued run
}

// NewRunStorage creates the storage.
func NewRunStorage(session *mg.Session) *RunStorage {
	return &RunStorage{coll: session.Collection("agent_runs"), tasks: session.Collection("tasks")}
}

// Create inserts a run. A queued one gets its place in line here, the one place that every
// producer of runs passes.
func (s *RunStorage) Create(ctx context.Context, r *model.Run) error {
	if r.State == model.RunQueued {
		if err := s.rank(ctx, r); err != nil {
			return err
		}
	}
	r.Live = model.IsLive(r.State)
	res, err := s.coll.InsertOne(ctx, r)
	if mongo.IsDuplicateKeyError(err) {
		var se mongo.ServerError
		if errors.As(err, &se) && se.HasErrorMessage(slotIndex) {
			return runner.ErrSlotTaken
		}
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

// ListByTask lists the session tenant's runs of a task, newest first (_id
// breaks ties between runs made in the same millisecond). Automatic reviews are
// left out: they did not work on the task, and its page shows them on their own.
// So are the runs of an orchestrator that has the task as its goal.
func (s *RunStorage) ListByTask(ctx context.Context, taskID bson.ObjectID, limit int64) ([]*model.Run, error) {
	// The auto-merge and tier activities list a task's runs with no HTTP
	// session: without a tenant refuse with an error, neither panic nor list
	// every tenant's runs.
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	filter := mg.WithTenant(ctx, bson.D{{Key: "taskID", Value: taskID}, {Key: "review", Value: nil}, {Key: fieldReviewCommit, Value: nil}, {Key: fieldOrchestrator, Value: nil}})
	cur, err := s.coll.Find(ctx, filter, options.Find().SetSort(bson.D{{Key: "createdAt", Value: -1}, {Key: "_id", Value: -1}}).SetLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("find runs: %w", err)
	}
	out := []*model.Run{}
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode runs: %w", err)
	}
	return out, nil
}

// Lease moves a queued run to preparing for one runner. The state filter
// makes it atomic: of two runners polling at once, one wins. The round of the task that the
// run was leased for is in the same write, so no leased run is without it.
func (s *RunStorage) Lease(ctx context.Context, tenantID string, id, runnerID bson.ObjectID, runnerName string, taskRound int, at time.Time) (*model.Run, error) {
	var r model.Run
	filter, update := grantEpoch(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: fieldState, Value: model.RunQueued}},
		bson.D{{Key: "$set", Value: bson.D{
			{Key: fieldState, Value: model.RunPreparing},
			{Key: "runnerID", Value: runnerID},
			{Key: "runnerName", Value: runnerName},
			{Key: "taskRound", Value: taskRound},
			{Key: "updatedAt", Value: at},
			{Key: "lastBeatAt", Value: at},
			{Key: model.LeasedAtField, Value: at},
			{Key: "confirmed", Value: false},
		}}})
	err := s.coll.FindOneAndUpdate(ctx, filter, update,
		options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrRunNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lease run: %w", err)
	}
	return &r, nil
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

// Waiting lists the caller's runs in state "waiting for you".
func (s *RunStorage) Waiting(ctx context.Context) ([]*model.Run, error) {
	cur, err := s.coll.Find(ctx, mg.MustWithOwner(ctx, bson.D{{Key: fieldState, Value: model.RunWaiting}}),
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
		writeFence(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: field + "." + strconv.Itoa(limit-1), Value: bson.D{{Key: opExists, Value: false}}}}),
		bson.D{{Key: "$push", Value: bson.D{{Key: field, Value: value}}}})
	if err != nil {
		return false, fmt.Errorf("push %s: %w", field, err)
	}
	return res.ModifiedCount == 1, nil
}

// Pull removes value from the list field (a reserved place given back).
func (s *RunStorage) Pull(ctx context.Context, tenantID string, id bson.ObjectID, field, value string) error {
	if _, err := s.coll.UpdateOne(ctx, writeFence(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}}),
		bson.D{{Key: "$pull", Value: bson.D{{Key: field, Value: value}}}}); err != nil {
		return fmt.Errorf("pull %s: %w", field, err)
	}
	return nil
}

// ReplaceInList replaces the first entry equal to old in the list field
// with replacement (a file's raw name by the name it was stored under).
func (s *RunStorage) ReplaceInList(ctx context.Context, tenantID string, id bson.ObjectID, field, old, replacement string) error {
	if _, err := s.coll.UpdateOne(ctx,
		writeFence(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}, {Key: field, Value: old}}),
		bson.D{{Key: "$set", Value: bson.D{{Key: field + ".$", Value: replacement}}}}); err != nil {
		return fmt.Errorf("replace in %s: %w", field, err)
	}
	return nil
}
