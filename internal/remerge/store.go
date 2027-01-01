package remerge

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/mg"
)

const (
	fieldState = "state"
	fieldLease = "lease"
	fieldTries = "tries"
)

// Store keeps the jobs.
type Store struct{ col *mongo.Collection }

// NewStore makes a Store.
func NewStore(ses *mg.Session) *Store { return &Store{col: ses.Collection("merge_resolutions")} }

// EnsureIndexes makes one job of a commit and lets old ones go.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := s.col.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}, {Key: "repo", Value: 1}, {Key: "sha", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}, {Key: fieldState, Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "createdAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(int32(keep.Seconds()))},
	})
	if err != nil {
		return fmt.Errorf("ensure resolution job indexes: %w", err)
	}
	return nil
}

// Want returns the job of the commit, a new one when there is none. One that no machine
// could do waits again; a result is never replaced.
func (s *Store) Want(ctx context.Context, j *Job) (*Job, error) {
	commit := bson.D{{Key: "tenantID", Value: j.TenantID}, {Key: "ownerID", Value: j.OwnerID}, {Key: "repo", Value: j.Repo}, {Key: "sha", Value: j.SHA}}
	failed := append(append(bson.D{}, commit...), bson.E{Key: fieldState, Value: Done}, bson.E{Key: "outcome", Value: proto.ResolutionUnavailable})
	if _, err := s.col.UpdateOne(ctx, failed, bson.D{
		{Key: "$set", Value: bson.D{{Key: fieldState, Value: Waiting}, {Key: fieldTries, Value: 0}, {Key: "taskID", Value: j.TaskID}, {Key: "createdAt", Value: j.CreatedAt}}},
		{Key: "$unset", Value: bson.D{{Key: "outcome", Value: ""}}},
	}); err != nil {
		return nil, fmt.Errorf("try a resolution job again: %w", err)
	}
	var out Job
	upsert := func() error {
		return s.col.FindOneAndUpdate(ctx, commit, bson.D{{Key: "$setOnInsert", Value: bson.D{
			{Key: "taskID", Value: j.TaskID}, {Key: fieldState, Value: Waiting}, {Key: fieldLease, Value: int64(0)}, {Key: fieldTries, Value: 0}, {Key: "createdAt", Value: j.CreatedAt},
		}}}, options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&out)
	}
	err := upsert()
	if mongo.IsDuplicateKeyError(err) { // two callers at once: the job is there now
		err = upsert()
	}
	if err != nil {
		return nil, fmt.Errorf("store resolution job: %w", err)
	}
	return &out, nil
}

// Take gives rn the newest job that waits, or that its machine is silent about: somebody may
// still wait for the newest.
func (s *Store) Take(ctx context.Context, rn *model.Runner, now time.Time) (*Job, error) {
	mine := bson.D{{Key: "tenantID", Value: rn.TenantID}, {Key: "ownerID", Value: rn.Owner()}}
	silent := append(append(bson.D{}, mine...), bson.E{Key: fieldState, Value: Running}, bson.E{Key: "leasedAt", Value: bson.D{{Key: "$lt", Value: now.Add(-Silence)}}})
	spent := append(append(bson.D{}, silent...), bson.E{Key: fieldTries, Value: bson.D{{Key: "$gte", Value: MaxLeases}}})
	if _, err := s.col.UpdateMany(ctx, spent, bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: Done}, {Key: "outcome", Value: proto.ResolutionUnavailable}}}}); err != nil {
		return nil, fmt.Errorf("end silent resolution jobs: %w", err)
	}
	free := append(append(bson.D{}, mine...), bson.E{Key: "$or", Value: bson.A{bson.D{{Key: fieldState, Value: Waiting}}, silent}})
	var j Job
	err := s.col.FindOneAndUpdate(ctx, free, bson.D{
		{Key: "$set", Value: bson.D{{Key: fieldState, Value: Running}, {Key: "runnerID", Value: rn.ID}, {Key: "leasedAt", Value: now}}},
		{Key: "$inc", Value: bson.D{{Key: fieldLease, Value: 1}, {Key: fieldTries, Value: 1}}},
	}, options.FindOneAndUpdate().SetSort(bson.D{{Key: "createdAt", Value: -1}}).SetReturnDocument(options.After)).Decode(&j)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoJob
	}
	if err != nil {
		return nil, fmt.Errorf("take a resolution job: %w", err)
	}
	return &j, nil
}

// leasedTo matches the job id while rn has it.
func leasedTo(rn *model.Runner, id bson.ObjectID) bson.D {
	return bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: rn.TenantID}, {Key: "runnerID", Value: rn.ID}, {Key: fieldState, Value: Running}}
}

// Report stores the result of the lease that rn has, ErrNotYours for any other.
func (s *Store) Report(ctx context.Context, rn *model.Runner, id bson.ObjectID, r *proto.ResolutionReport) error {
	res, err := s.col.UpdateOne(ctx, append(leasedTo(rn, id), bson.E{Key: fieldLease, Value: r.Lease}),
		bson.D{{Key: "$set", Value: bson.D{{Key: fieldState, Value: Done}, {Key: "outcome", Value: r.Outcome}, {Key: "patch", Value: r.Patch}}}})
	if err != nil {
		return fmt.Errorf("store the result of a resolution job: %w", err)
	}
	if res.MatchedCount == 0 {
		return ErrNotYours
	}
	return nil
}

// Get loads a job of the tenant.
func (s *Store) Get(ctx context.Context, tenantID string, id bson.ObjectID) (*Job, error) {
	return s.one(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}})
}

// Working returns the task of the job that rn does now for the repo, ErrNoJob when
// there is none.
func (s *Store) Working(ctx context.Context, rn *model.Runner, id bson.ObjectID, repo string) (bson.ObjectID, error) {
	j, err := s.one(ctx, append(leasedTo(rn, id), bson.E{Key: "repo", Value: repo}))
	if err != nil {
		return bson.NilObjectID, err
	}
	return j.TaskID, nil
}

func (s *Store) one(ctx context.Context, f bson.D) (*Job, error) {
	var j Job
	err := s.col.FindOne(ctx, f).Decode(&j)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoJob
	}
	if err != nil {
		return nil, fmt.Errorf("load resolution job: %w", err)
	}
	return &j, nil
}
