package reaction

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Store keeps the records in "task_reactions". The hub and Temporal activities
// call it, so it takes the tenant from ctx and refuses an empty one.
type Store struct{ col *mongo.Collection }

const (
	fieldState      = "state"
	fieldForRelease = "forRelease"
)

// NewStore creates the store.
func NewStore(ses *mg.Session) *Store { return &Store{col: ses.Collection("task_reactions")} }

func scoped(ctx context.Context, f bson.D) (bson.D, error) {
	if tenant.Get(ctx) == "" {
		return nil, errx.Unauthorized("no tenant in the context")
	}
	return mg.WithTenant(ctx, f), nil
}

// EnsureIndexes: one record per task, commit and kind of review, and beside it one that is
// for the release alone.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.col, []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "sha", Value: 1}, {Key: "review", Value: 1}, {Key: fieldForRelease, Value: 1}},
		Options: options.Index().SetUnique(true),
	}})
	if err != nil {
		return fmt.Errorf("ensure reaction indexes: %w", err)
	}
	return mg.DropIndex(ctx, s.col, "tenantID_1_taskID_1_sha_1_review_1") // allowed no second record
}

// Request stores r (isNew), or finds the record that is there: its hold only gets
// stricter. A replaced one that is current again counts again; reviewers that
// were stopped because of the newer commit are not counted against it. A verdict
// that comes to count, or counts again, is about the round it is asked for now.
func (s *Store) Request(ctx context.Context, r *Record) (stored *Record, isNew bool, err error) {
	f, err := scoped(ctx, bson.D{{Key: "taskID", Value: r.TaskID}, {Key: "sha", Value: r.SHA}, {Key: "review", Value: r.Review}, scopeOf(r.ForRelease)})
	if err != nil {
		return nil, false, err
	}
	if !r.ForRelease { // that one is asked for once
		if err = s.dropSetAside(ctx, f); err != nil {
			return nil, false, err
		}
	}
	r.ID, r.TenantID, r.CreatedAt, r.UpdatedAt = bson.NewObjectID(), tenant.Get(ctx), utc.Now(), utc.Now()
	_, err = s.col.InsertOne(ctx, r)
	if err == nil {
		return r, true, nil
	}
	if !mongo.IsDuplicateKeyError(err) {
		return nil, false, fmt.Errorf("store review request: %w", err)
	}
	var have Record
	if err = s.col.FindOne(ctx, f).Decode(&have); err != nil {
		return nil, false, fmt.Errorf("load review request: %w", err)
	}
	if have.foreign() && !have.ForRelease {
		return &have, false, errFinishing
	}
	if holds := Strictest(have.Holds, r.Holds); holds != have.Holds || have.Stale || (have.AnyModel && !r.AnyModel) {
		set := bson.D{{Key: "holds", Value: holds}, {Key: "stale", Value: false}, {Key: "round", Value: r.Round}, {Key: "anyModel", Value: have.AnyModel && r.AnyModel}, {Key: "updatedAt", Value: r.CreatedAt}}
		if err = s.setRequested(ctx, f, set, &have); err != nil {
			return nil, false, err
		}
		have.Holds, have.Stale, have.AnyModel = holds, false, have.AnyModel && r.AnyModel
	}
	var add bson.D
	if len(r.Left) > 0 {
		add = append(add, bson.E{Key: "left", Value: bson.D{{Key: "$each", Value: r.Left}}})
	}
	if len(r.Skipped) > 0 {
		add = append(add, bson.E{Key: "skipped", Value: bson.D{{Key: "$each", Value: r.Skipped}}})
	}
	if len(add) > 0 {
		if _, err = s.col.UpdateOne(ctx, f, bson.D{{Key: "$addToSet", Value: add}}); err != nil {
			return nil, false, fmt.Errorf("note what no review reads: %w", err)
		}
	}
	return &have, false, nil
}

// Retire makes the records of the repo stale, except the ones of keep and those for the
// release alone, which no work of the task replaces.
func (s *Store) Retire(ctx context.Context, taskID bson.ObjectID, repo string, keep []string) error {
	f, err := scoped(ctx, bson.D{
		{Key: "taskID", Value: taskID}, {Key: "repo", Value: repo}, {Key: "sha", Value: bson.D{{Key: "$nin", Value: keep}}}, scopeOf(false), current(),
	})
	if err != nil {
		return err
	}
	if _, err = s.col.UpdateMany(ctx, f, bson.D{{Key: "$set", Value: bson.D{{Key: "stale", Value: true}, {Key: "updatedAt", Value: utc.Now()}}}}); err != nil {
		return fmt.Errorf("mark older reviews: %w", err)
	}
	return nil
}

// Get loads one record.
func (s *Store) Get(ctx context.Context, id bson.ObjectID) (*Record, error) {
	f, err := scoped(ctx, bson.D{{Key: "_id", Value: id}})
	if err != nil {
		return nil, err
	}
	var r Record
	err = s.col.FindOne(ctx, f).Decode(&r)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get review record: %w", err)
	}
	return &r, nil
}

// AddAttempt appends a, only as attempt number n (from 0) of a record that still
// waits. False: another call added it, or the review is over.
func (s *Store) AddAttempt(ctx context.Context, id bson.ObjectID, n int, a *Attempt) (bool, error) {
	f := bson.D{
		{Key: "_id", Value: id}, {Key: fieldState, Value: StateRequested}, current(),
		{Key: fmt.Sprintf("attempts.%d", n), Value: bson.D{{Key: "$exists", Value: false}}},
	}
	return s.update(ctx, append(f, sameRenewal(ctx)...), bson.D{{Key: "$push", Value: bson.D{{Key: "attempts", Value: a}}}, {Key: "$set", Value: bson.D{{Key: "updatedAt", Value: utc.Now()}}}})
}

// EndAttempt notes why the attempt of runID gave no verdict. A verdict that was
// first wins: then it reports false.
func (s *Store) EndAttempt(ctx context.Context, id, runID bson.ObjectID, problem string) (bool, error) {
	return s.update(ctx, waitsFor(id, runID), bson.D{{Key: "$set", Value: bson.D{{Key: "attempts.$.problem", Value: problem}, {Key: "updatedAt", Value: utc.Now()}}}})
}

// Settle stores the verdict of runID, once, while the record waits for that run.
// round: see Record.Round.
// file: the verdict was set aside and its follow-ups are still to be filed (FileFollowUps).
func (s *Store) Settle(ctx context.Context, id, runID bson.ObjectID, v *taskmodel.Review, round int, file bool, at time.Time) (bool, error) {
	state := StateOK
	if v.Verdict != taskmodel.ReviewOK || v.LeftBack() { // the back of another reviewer stands, and this review holds with it
		state = StateBack
	}
	return s.update(ctx, append(waitsFor(id, runID), current()),
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: state}, {Key: "verdict", Value: v}, {Key: "round", Value: round}, {Key: "fileFollowUps", Value: file}, {Key: "endedAt", Value: at}, {Key: "updatedAt", Value: at}}}})
}

// Take stores the verdict of a review that somebody else started, given at that
// time, while the record waits.
func (s *Store) Take(ctx context.Context, id bson.ObjectID, v *taskmodel.Review, at time.Time) (bool, error) {
	state := StateOK
	if v.Verdict != taskmodel.ReviewOK {
		state = StateBack
	}
	return s.update(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldState, Value: StateRequested}, current()},
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: state}, {Key: "verdict", Value: v}, {Key: "taken", Value: true}, {Key: "endedAt", Value: at}, {Key: "updatedAt", Value: utc.Now()}}}})
}

// Beside puts a back that is only a record beside the ok of another review in place of
// the one that was stored, or one that was set aside: that keeps its state.
func (s *Store) Beside(ctx context.Context, id bson.ObjectID, v *taskmodel.Review) error {
	state := StateOK
	if v.Verdict == taskmodel.ReviewBack || v.LeftBack() { // as Settle decides
		state = StateBack
	}
	was := bson.A{StateBack}
	if v.Foreign || v.Late { // a late ok is not in state back
		was = append(was, StateOK)
	}
	_, err := s.update(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldState, Value: bson.D{{Key: "$in", Value: was}}}},
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: state}, {Key: "verdict", Value: v}, {Key: "updatedAt", Value: utc.Now()}}}})
	return err
}

// Published notes that the verdict of the run got its comment.
func (s *Store) Published(ctx context.Context, id, runID bson.ObjectID) error {
	_, err := s.update(ctx, bson.D{{Key: "_id", Value: id}}, bson.D{{Key: "$set", Value: bson.D{{Key: "saidRun", Value: runID}}}})
	return err
}

// Drop makes a record that still waits stale: its commit is not to be reviewed.
func (s *Store) Drop(ctx context.Context, id bson.ObjectID) error {
	_, err := s.update(ctx, bson.D{{Key: "_id", Value: id}, {Key: fieldState, Value: StateRequested}},
		bson.D{{Key: "$set", Value: bson.D{{Key: "stale", Value: true}, {Key: "updatedAt", Value: utc.Now()}}}})
	return err
}

// scopeOf matches the records for the release alone, or those of the task.
func scopeOf(forRelease bool) bson.E {
	if forRelease {
		return bson.E{Key: fieldForRelease, Value: true}
	}
	return bson.E{Key: fieldForRelease, Value: bson.D{{Key: "$ne", Value: true}}}
}

// current matches the records no newer commit replaced.
func current() bson.E { return bson.E{Key: "stale", Value: bson.D{{Key: "$ne", Value: true}}} }

// waitsFor matches the record while the attempt of runID is open.
func waitsFor(id, runID bson.ObjectID) bson.D {
	return bson.D{{Key: "_id", Value: id}, {Key: fieldState, Value: StateRequested}, {Key: "attempts", Value: bson.D{{Key: "$elemMatch", Value: bson.D{
		{Key: "runID", Value: runID}, {Key: "problem", Value: bson.D{{Key: "$exists", Value: false}}},
	}}}}}
}

// GiveUp ends a record that still waits without a verdict. A replaced one is not given up:
// it may come back. Nor is one whose startOver has put aside seen, the run judged by.
func (s *Store) GiveUp(ctx context.Context, id, seen bson.ObjectID, state, reason string) (bool, error) {
	now := utc.Now()
	f := bson.D{{Key: "_id", Value: id}, {Key: fieldState, Value: StateRequested}, current()}
	f = append(f, sameRenewal(ctx)...)
	if !seen.IsZero() {
		f = append(f, bson.E{Key: "attempts.runID", Value: seen})
	}
	return s.update(ctx, f,
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: state}, {Key: "reason", Value: reason}, {Key: "endedAt", Value: now}, {Key: "updatedAt", Value: now}}}})
}

func (s *Store) update(ctx context.Context, f, u bson.D) (bool, error) {
	f, err := scoped(ctx, f)
	if err != nil {
		return false, err
	}
	res, err := s.col.UpdateOne(ctx, f, u)
	if err != nil {
		return false, fmt.Errorf("update review record: %w", err)
	}
	return res.MatchedCount > 0, nil
}
