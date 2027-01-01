// Package storage keeps the code-rules check jobs in MongoDB (rules_checks).
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/rulescheck"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/mg"
)

const (
	fieldState  = "state"
	fieldTries  = "tries"
	fieldReason = "reason"

	silentReason = "the last machine that took it stopped answering"
)

// Mongo is rulescheck.Queue.
type Mongo struct{ col *mongo.Collection }

var _ rulescheck.Queue = (*Mongo)(nil)

// New makes the store.
func New(ses *mg.Session) *Mongo { return &Mongo{col: ses.Collection("rules_checks")} }

// EnsureIndexes: a head and base of a pull request have one job, and ended jobs go.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.col, []mongo.IndexModel{
		{
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}, {Key: "repo", Value: 1},
				{Key: "number", Value: 1}, {Key: "head", Value: 1}, {Key: "base", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}, {Key: fieldState, Value: 1}, {Key: "createdAt", Value: 1}}},
		// the sweep of silent tries has no tenant
		{Keys: bson.D{{Key: fieldState, Value: 1}, {Key: "beatAt", Value: 1}}},
		{ // a job without an outcome has no endedAt and stays
			Keys:    bson.D{{Key: "endedAt", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(int32(rulescheck.Kept.Seconds())),
		},
	})
	if err != nil {
		return fmt.Errorf("ensure code-rules check indexes: %w", err)
	}
	return nil
}

// Add stores j, or returns the job of its identity as it is.
func (s *Mongo) Add(ctx context.Context, j *rulescheck.Job) (*rulescheck.Job, error) {
	identity := bson.D{{Key: "tenantID", Value: j.TenantID}, {Key: "ownerID", Value: j.OwnerID}, {Key: "repo", Value: j.Repo},
		{Key: "number", Value: j.Number}, {Key: "head", Value: j.Head}, {Key: "base", Value: j.Base}}
	var out rulescheck.Job
	upsert := func() error {
		return s.col.FindOneAndUpdate(ctx, identity, bson.D{{Key: "$setOnInsert", Value: bson.D{
			{Key: fieldState, Value: proto.RulesWaiting}, {Key: "lease", Value: int64(0)}, {Key: fieldTries, Value: 0}, {Key: "createdAt", Value: j.CreatedAt},
		}}}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&out)
	}
	err := upsert()
	if mongo.IsDuplicateKeyError(err) { // two callers at once: the job is there now
		err = upsert()
	}
	if err != nil {
		return nil, fmt.Errorf("store a code-rules check: %w", err)
	}
	return &out, nil
}

// Take gives rn the oldest waiting job of one of repos, after it ended the silent tries.
func (s *Mongo) Take(ctx context.Context, rn *model.Runner, repos []string, now time.Time) (*rulescheck.Job, error) {
	mine := bson.D{{Key: "tenantID", Value: rn.TenantID}, {Key: "ownerID", Value: rn.Owner()}}
	if err := s.expire(ctx, mine, now); err != nil {
		return nil, err
	}
	filter := append(bson.D{{Key: fieldState, Value: proto.RulesWaiting}, {Key: "repo", Value: bson.D{{Key: "$in", Value: repos}}}}, mine...)
	var j rulescheck.Job
	err := s.col.FindOneAndUpdate(ctx, filter, bson.D{
		{Key: "$set", Value: bson.D{{Key: fieldState, Value: proto.RulesLeased}, {Key: "runnerID", Value: rn.ID}, {Key: "beatAt", Value: now}}},
		{Key: "$inc", Value: bson.D{{Key: "lease", Value: 1}, {Key: fieldTries, Value: 1}}},
		{Key: "$unset", Value: bson.D{{Key: fieldReason, Value: ""}}},
	}, options.FindOneAndUpdate().SetSort(bson.D{{Key: "createdAt", Value: 1}, {Key: "_id", Value: 1}}).SetReturnDocument(options.After)).Decode(&j)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, rulescheck.ErrNoJob
	}
	if err != nil {
		return nil, fmt.Errorf("take a code-rules check: %w", err)
	}
	return &j, nil
}

// Untake implements rulescheck.Queue. The lease number goes back too: nobody saw it.
func (s *Mongo) Untake(ctx context.Context, j *rulescheck.Job) error {
	filter := bson.D{{Key: "_id", Value: j.ID}, {Key: "tenantID", Value: j.TenantID}, {Key: "runnerID", Value: j.RunnerID},
		{Key: "lease", Value: j.Lease}, {Key: fieldState, Value: proto.RulesLeased}}
	_, err := s.col.UpdateOne(ctx, filter, bson.D{
		{Key: "$set", Value: bson.D{{Key: fieldState, Value: proto.RulesWaiting}}},
		{Key: "$inc", Value: bson.D{{Key: "lease", Value: -1}, {Key: fieldTries, Value: -1}}},
		{Key: "$unset", Value: bson.D{{Key: "runnerID", Value: ""}, {Key: "beatAt", Value: ""}}},
	})
	if err != nil {
		return fmt.Errorf("take back a code-rules check: %w", err)
	}
	return nil
}

// Expire implements rulescheck.Queue.
func (s *Mongo) Expire(ctx context.Context, now time.Time) error { return s.expire(ctx, bson.D{}, now) }

// given are the states of a job that a machine has.
var given = bson.E{Key: fieldState, Value: bson.D{{Key: "$in", Value: bson.A{proto.RulesLeased, proto.RulesRunning}}}}

// expire counts a failed try for every job whose machine went silent. The cutoff is in
// the write, so a sign of life that came first keeps the job.
func (s *Mongo) expire(ctx context.Context, mine bson.D, now time.Time) error {
	silent := append(bson.D{given, {Key: "beatAt", Value: bson.D{{Key: "$lt", Value: now.Add(-rulescheck.Silence)}}}}, mine...)
	_, err := s.fail(ctx, silent, silentReason, nil, now)
	return err
}

// fail ends the try of the matched jobs: they wait again, and after the last try they are
// an error. answered is stored with it, nil for a silent machine. It counts the tries it ended.
func (s *Mongo) fail(ctx context.Context, which bson.D, reason string, answered *rulescheck.Answer, now time.Time) (int64, error) {
	set := bson.D{{Key: fieldReason, Value: reason}}
	if answered != nil {
		set = append(set, bson.E{Key: "answered", Value: answered})
	}
	var ended int64
	for _, c := range []struct{ tries, set bson.D }{
		{bson.D{{Key: "$lt", Value: rulescheck.MaxTries}}, bson.D{{Key: fieldState, Value: proto.RulesWaiting}}},
		{bson.D{{Key: "$gte", Value: rulescheck.MaxTries}}, bson.D{{Key: fieldState, Value: proto.RulesError}, {Key: "endedAt", Value: now}}},
	} {
		filter := append(append(bson.D{}, which...), bson.E{Key: fieldTries, Value: c.tries})
		res, err := s.col.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: append(c.set, set...)}})
		if err != nil {
			return ended, fmt.Errorf("end a try of a code-rules check: %w", err)
		}
		ended += res.MatchedCount
	}
	return ended, nil
}
