// Package storage keeps the lanes of conflict-repair runs in MongoDB: one document per
// tenant, repo and pull request, every change one conditional write.
package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/pkg/mg"
)

var _ repair.Lanes = (*Storage)(nil)

// Storage implements repair.Lanes on "repair_lanes". The tenant is passed in: the callers
// are activities and the sweep, which have no HTTP session.
type Storage struct {
	coll *mongo.Collection
}

// New creates the storage.
func New(session *mg.Session) *Storage {
	return &Storage{coll: session.Collection("repair_lanes")}
}

// EnsureIndexes: one lane per pull request of a repo of a tenant; a run finds its lane.
func (s *Storage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "repo", Value: 1}, {Key: "pr", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "runID", Value: 1}}},
		{Keys: bson.D{{Key: "phase", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("repair lane indexes: %w", err)
	}
	return nil
}

func key(tenantID, repo string, pr int) bson.D {
	return bson.D{{Key: "tenantID", Value: tenantID}, {Key: "repo", Value: strings.ToLower(repo)}, {Key: "pr", Value: pr}}
}

func one(ctx context.Context, c *mongo.Collection, filter bson.D) (*model.Lane, error) {
	var l model.Lane
	err := c.FindOne(ctx, filter).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, repair.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read a repair lane: %w", err)
	}
	return &l, nil
}

// Get reads the lane of a pull request; repair.ErrNotFound when it never had one.
func (s *Storage) Get(ctx context.Context, tenantID, repo string, pr int) (*model.Lane, error) {
	return one(ctx, s.coll, key(tenantID, repo, pr))
}

// ByRun reads the lane whose run is runID; repair.ErrNotFound when it moved on.
func (s *Storage) ByRun(ctx context.Context, tenantID string, runID bson.ObjectID) (*model.Lane, error) {
	return one(ctx, s.coll, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "runID", Value: runID}})
}

// Reserve wins the lane for l.RunID and counts the run of day, in one write: only while
// no run owns the lane and the day has a run left. A head still waiting for its judgement
// is cleared: the owner of the reservation reads the head of now before it makes a run. False: another look owns
// it, or the day is used up.
func (s *Storage) Reserve(ctx context.Context, l *model.Lane) (bool, error) {
	set := bson.D{
		{Key: "runID", Value: l.RunID}, {Key: "taskID", Value: l.TaskID}, {Key: "taskKey", Value: l.TaskKey}, {Key: "projectID", Value: l.ProjectID},
		{Key: "head", Value: l.Head}, {Key: "phase", Value: model.Reserved}, {Key: "at", Value: l.At}, {Key: "deadline", Value: l.Deadline}, {Key: "look", Value: ""}, {Key: "why", Value: ""}, {Key: "left", Value: false},
		{Key: "handoffUntil", Value: nil}, // the lease of the run before does not hold this one's hand-over
	}
	sameDay := append(free(l), bson.E{Key: "day", Value: l.Day}, bson.E{Key: "count", Value: bson.D{{Key: "$lt", Value: model.RunsPerDay}}})
	res, err := s.coll.UpdateOne(ctx, sameDay, bson.D{{Key: "$set", Value: set}, {Key: "$inc", Value: bson.D{{Key: "count", Value: 1}}}})
	if err != nil || res.MatchedCount == 1 {
		return err == nil, wrap(err)
	}
	newDay := append(free(l), bson.E{Key: "day", Value: bson.D{{Key: "$lt", Value: l.Day}}})
	res, err = s.coll.UpdateOne(ctx, newDay, bson.D{{Key: "$set", Value: append(set, bson.E{Key: "day", Value: l.Day}, bson.E{Key: "count", Value: 1})}})
	if err != nil || res.MatchedCount == 1 {
		return err == nil, wrap(err)
	}
	doc := *l
	doc.Repo, doc.Phase, doc.Count = strings.ToLower(l.Repo), model.Reserved, 1
	_, err = s.coll.InsertOne(ctx, &doc)
	if mongo.IsDuplicateKeyError(err) { // the lane is there: owned, used up, or of a later day
		return false, nil
	}
	return err == nil, wrap(err)
}

// Refuse wins the free lane for the hand-over of a head that gets no run: ending at once,
// and the count of the day stays. No look is admitted meanwhile. False: another look owns
// the lane.
func (s *Storage) Refuse(ctx context.Context, l *model.Lane) (bool, error) {
	update := append(refusal(l), bson.E{Key: "$setOnInsert", Value: bson.D{{Key: "day", Value: l.Day}, {Key: "count", Value: 0}}})
	_, err := s.coll.UpdateOne(ctx, free(l), update, options.UpdateOne().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) { // the lane is there and owned
		return false, nil
	}
	return err == nil, wrap(err)
}

// RefuseUsedUp is Refuse for the quota: only while the runs of l.Day are used up. False
// also when one is left: a run that held the lane meanwhile is over, or a new day began.
func (s *Storage) RefuseUsedUp(ctx context.Context, l *model.Lane) (bool, error) {
	day, err := time.Parse(time.DateOnly, l.Day)
	if err != nil {
		return false, fmt.Errorf("the day of a repair lane: %w", err)
	}
	// l was made before this write, maybe before midnight: the database judges the day now.
	today := bson.D{{Key: "$lt", Value: bson.A{"$$NOW", day.AddDate(0, 0, 1)}}}
	filter := append(free(l), bson.E{Key: "day", Value: l.Day}, bson.E{Key: "count", Value: bson.D{{Key: "$gte", Value: model.RunsPerDay}}}, bson.E{Key: "$expr", Value: today})
	res, err := s.coll.UpdateOne(ctx, filter, refusal(l))
	if err != nil {
		return false, wrap(err)
	}
	return res.MatchedCount == 1, nil
}

// free finds the lane of l while no run owns it.
func free(l *model.Lane) bson.D {
	return append(key(l.TenantID, l.Repo, l.PR), bson.E{Key: "phase", Value: bson.D{{Key: "$nin", Value: model.Unfinished}}})
}

func refusal(l *model.Lane) bson.D {
	return bson.D{{Key: "$set", Value: bson.D{
		{Key: "runID", Value: l.RunID}, {Key: "taskID", Value: l.TaskID}, {Key: "taskKey", Value: l.TaskKey}, {Key: "projectID", Value: l.ProjectID},
		{Key: "head", Value: l.Head}, {Key: "phase", Value: model.Ending}, {Key: "at", Value: l.At}, {Key: "deadline", Value: l.Deadline}, {Key: "look", Value: ""}, {Key: "why", Value: l.Why}, {Key: "left", Value: false},
		{Key: "handoffUntil", Value: nil},
	}}}
}

func wrap(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("write a repair lane: %w", err)
}

// Move moves the lane of runID from one of from to phase, and keeps l.Left when it is set.
// False: another actor moved it first, the lane is another run's, or a start finds it left.
func (s *Storage) Move(ctx context.Context, l *model.Lane, from []string, phase string) (bool, error) {
	filter := append(key(l.TenantID, l.Repo, l.PR), bson.E{Key: "runID", Value: l.RunID}, bson.E{Key: "phase", Value: bson.D{{Key: "$in", Value: from}}})
	if phase == model.Started { // another try may have marked it since the caller read it
		filter = append(filter, bson.E{Key: "left", Value: bson.D{{Key: "$ne", Value: true}}})
	}
	set := bson.D{{Key: "phase", Value: phase}}
	if l.Left {
		set = append(set, bson.E{Key: "left", Value: true})
	}
	update := bson.D{{Key: "$set", Value: set}}
	res, err := s.coll.UpdateOne(ctx, filter, update)
	if err != nil {
		return false, wrap(err)
	}
	return res.MatchedCount == 1, nil
}

// Drop moves the reserved lane of runID to ending, gives its run of the day back and keeps
// l.Left, in one write. False: see Move.
func (s *Storage) Drop(ctx context.Context, l *model.Lane) (bool, error) {
	filter := append(key(l.TenantID, l.Repo, l.PR), bson.E{Key: "runID", Value: l.RunID}, bson.E{Key: "phase", Value: model.Reserved})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{
		{Key: "$set", Value: bson.D{{Key: "phase", Value: model.Ending}, {Key: "left", Value: l.Left}}},
		{Key: "$inc", Value: bson.D{{Key: "count", Value: -1}}},
	})
	if err != nil {
		return false, wrap(err)
	}
	return res.MatchedCount == 1, nil
}

// TakeHandoff leases the hand-over of the ending lane of runID to one try until until, and
// puts the number of that try into l, and the stored Left, which may be newer than l.
func (s *Storage) TakeHandoff(ctx context.Context, l *model.Lane, now, until time.Time) (bool, error) {
	filter := append(key(l.TenantID, l.Repo, l.PR), bson.E{Key: "runID", Value: l.RunID}, bson.E{Key: "phase", Value: model.Ending},
		bson.E{Key: "$or", Value: bson.A{bson.D{{Key: "handoffUntil", Value: nil}}, bson.D{{Key: "handoffUntil", Value: bson.D{{Key: "$lte", Value: now}}}}}})
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "handoffUntil", Value: until}}}, {Key: "$inc", Value: bson.D{{Key: "handoffTry", Value: 1}}}}
	var taken model.Lane
	err := s.coll.FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&taken)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, wrap(err)
	}
	l.HandoffTry, l.Left = taken.HandoffTry, taken.Left
	return true, nil
}

// Finish moves the ending lane to done, with look the head still to judge ("" = none).
// False: the lease of this try ran out and another one took the hand-over.
func (s *Storage) Finish(ctx context.Context, l *model.Lane, look string) (bool, error) {
	filter := append(key(l.TenantID, l.Repo, l.PR), bson.E{Key: "runID", Value: l.RunID}, bson.E{Key: "phase", Value: model.Ending}, bson.E{Key: "handoffTry", Value: l.HandoffTry})
	res, err := s.coll.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "phase", Value: model.Done}, {Key: "look", Value: look}}}})
	if err != nil {
		return false, wrap(err)
	}
	return res.MatchedCount == 1, nil
}

// Looked clears the waiting look of the run of l once it was judged; one that a later run
// left stays, also at the same head.
func (s *Storage) Looked(ctx context.Context, l *model.Lane) error {
	_, err := s.coll.UpdateOne(ctx, append(key(l.TenantID, l.Repo, l.PR), bson.E{Key: "runID", Value: l.RunID}, bson.E{Key: "look", Value: l.Look}), bson.D{{Key: "$set", Value: bson.D{{Key: "look", Value: ""}}}})
	return wrap(err)
}

// OwnedForTask says whether a run owns a lane of the task, of any pull request. A read
// for an early answer only: the grant on the task decides.
func (s *Storage) OwnedForTask(ctx context.Context, tenantID string, taskID bson.ObjectID) (bool, error) {
	n, err := s.coll.CountDocuments(ctx, bson.D{{Key: "tenantID", Value: tenantID}, {Key: "taskID", Value: taskID}, {Key: "phase", Value: bson.D{{Key: "$in", Value: model.Unfinished}}}}, options.Count().SetLimit(1))
	if err != nil {
		return false, fmt.Errorf("read the repair lanes of a task: %w", err)
	}
	return n > 0, nil
}

// Unsettled lists the lanes of every tenant that a run owns or whose new head waits for
// its judgement, for the sweep that finishes what a crash or a timeout left.
func (s *Storage) Unsettled(ctx context.Context) ([]model.Lane, error) {
	filter := bson.D{{Key: "$or", Value: bson.A{
		bson.D{{Key: "phase", Value: bson.D{{Key: "$in", Value: model.Unfinished}}}},
		bson.D{{Key: "look", Value: bson.D{{Key: "$nin", Value: bson.A{nil, ""}}}}},
	}}}
	cur, err := s.coll.Find(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list unsettled repair lanes: %w", err)
	}
	var out []model.Lane
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("read unsettled repair lanes: %w", err)
	}
	return out, nil
}
