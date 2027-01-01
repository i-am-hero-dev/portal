package testtrain

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

const fieldState = "state"

// Store keeps the jobs in "test_jobs".
type Store struct{ col *mongo.Collection }

// NewStore creates the store.
func NewStore(ses *mg.Session) *Store { return &Store{col: ses.Collection("test_jobs")} }

// EnsureIndexes: a commit has one job per kind and run, and a machine runs one job of a kind.
func (s *Store) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.col, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "repo", Value: 1}, {Key: "sha", Value: 1}, {Key: "kind", Value: 1}, {Key: "run", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "runnerID", Value: 1}, {Key: "kind", Value: 1}},
			Options: options.Index().SetUnique(true).SetPartialFilterExpression(bson.D{{Key: fieldState, Value: Running}}),
		},
		{ // a job that waits or runs has no endedAt and stays
			Keys:    bson.D{{Key: "endedAt", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(int32(kept.Seconds())),
		},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "ownerID", Value: 1}, {Key: fieldState, Value: 1}, {Key: "createdAt", Value: 1}}},
	})
	if err != nil {
		return fmt.Errorf("ensure test job indexes: %w", err)
	}
	return mg.DropIndex(ctx, s.col, "tenantID_1_repo_1_sha_1_kind_1") // allowed one run only
}

// Add stores j, or adds its tasks to the job of that run which is there already: several
// tasks share the tests of a commit.
func (s *Store) Add(ctx context.Context, j *Job) (*Job, error) {
	var out Job
	gens := make(bson.D, 0, len(j.TaskIDs))
	for _, id := range j.TaskIDs {
		gens = append(gens, bson.E{Key: genOf(id), Value: j.Gen})
	}
	set := func() error {
		return s.col.FindOneAndUpdate(ctx,
			bson.D{{Key: "tenantID", Value: j.TenantID}, {Key: "repo", Value: j.Repo}, {Key: "sha", Value: j.SHA}, {Key: "kind", Value: j.Kind}, {Key: "run", Value: j.Run}},
			bson.D{
				{Key: "$setOnInsert", Value: bson.D{
					{Key: "ownerID", Value: j.OwnerID}, {Key: "command", Value: j.Command}, {Key: "limit", Value: j.Limit},
					{Key: fieldState, Value: Waiting}, {Key: "lease", Value: int64(0)}, {Key: "tries", Value: 0}, {Key: "createdAt", Value: j.CreatedAt},
				}},
				{Key: "$addToSet", Value: bson.D{{Key: "taskIDs", Value: bson.D{{Key: "$each", Value: j.TaskIDs}}}}},
				{Key: "$max", Value: gens},
			},
			options.FindOneAndUpdate().SetUpsert(true).SetReturnDocument(options.After)).Decode(&out)
	}
	err := set()
	if mongo.IsDuplicateKeyError(err) { // two callers at once: the job is there now
		err = set()
	}
	if err != nil {
		return nil, fmt.Errorf("store test job: %w", err)
	}
	return &out, nil
}

// Take gives rn the oldest waiting job of a kind that does not run there, ErrNoJob
// when there is none.
func (s *Store) Take(ctx context.Context, rn *model.Runner, now time.Time) (*Job, error) {
	mine := bson.D{{Key: "tenantID", Value: rn.TenantID}, {Key: "ownerID", Value: rn.Owner()}}
	if err := s.takeBack(ctx, mine, now); err != nil {
		return nil, err
	}
	for range 5 {
		var busy []string
		if err := s.col.Distinct(ctx, "kind", bson.D{{Key: "runnerID", Value: rn.ID}, {Key: fieldState, Value: Running}}).Decode(&busy); err != nil {
			return nil, fmt.Errorf("list the test lanes in use: %w", err)
		}
		filter := append(bson.D{{Key: fieldState, Value: Waiting}, {Key: "kind", Value: bson.D{{Key: "$nin", Value: append([]string{}, busy...)}}}}, mine...)
		var j Job
		err := s.col.FindOneAndUpdate(ctx, filter, bson.D{
			{Key: "$set", Value: bson.D{
				{Key: fieldState, Value: Running}, {Key: "runnerID", Value: rn.ID}, {Key: "runnerName", Value: rn.Name},
				{Key: "startedAt", Value: now}, {Key: "beatAt", Value: now},
			}},
			{Key: "$inc", Value: bson.D{{Key: "lease", Value: 1}, {Key: "tries", Value: 1}}},
			{Key: "$unset", Value: bson.D{{Key: "log", Value: ""}}},
		}, options.FindOneAndUpdate().SetSort(bson.D{{Key: "createdAt", Value: 1}, {Key: "_id", Value: 1}}).SetReturnDocument(options.After)).Decode(&j)
		switch {
		case errors.Is(err, mongo.ErrNoDocuments):
			return nil, ErrNoJob
		case mongo.IsDuplicateKeyError(err):
			continue // another request of this machine has just filled that lane
		case err != nil:
			return nil, fmt.Errorf("take a test job: %w", err)
		}
		return &j, nil
	}
	return nil, ErrNoJob
}

// takeBack frees the jobs of machines that went silent.
func (s *Store) takeBack(ctx context.Context, mine bson.D, now time.Time) error {
	silent := append(bson.D{{Key: fieldState, Value: Running}, {Key: "beatAt", Value: bson.D{{Key: "$lt", Value: now.Add(-Silence)}}}}, mine...)
	for _, c := range []struct{ tries, set bson.D }{
		{bson.D{{Key: "$lt", Value: MaxTries}}, bson.D{{Key: fieldState, Value: Waiting}}},
		{bson.D{{Key: "$gte", Value: MaxTries}}, bson.D{{Key: fieldState, Value: Broken}, {Key: "endedAt", Value: now}, {Key: "reason", Value: "every machine that took it stopped answering"}}},
	} {
		filter := append(append(bson.D{}, silent...), bson.E{Key: "tries", Value: c.tries})
		if _, err := s.col.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: c.set}}); err != nil {
			return fmt.Errorf("take back silent test jobs: %w", err)
		}
	}
	return nil
}

// Report stores what rn says about its job, ErrNotYours when it is not its any more.
func (s *Store) Report(ctx context.Context, rn *model.Runner, id bson.ObjectID, r *Report, now time.Time) error {
	set := bson.D{{Key: fieldState, Value: r.State}, {Key: "beatAt", Value: now}, {Key: "log", Value: r.Log}}
	up := bson.D{}
	switch r.State {
	case Running:
	case Waiting: // given back by a machine that stops: not a try
		up = append(up, bson.E{Key: "$inc", Value: bson.D{{Key: "tries", Value: -1}}})
	default:
		set = append(set, bson.E{Key: "exitCode", Value: r.ExitCode}, bson.E{Key: "reason", Value: r.Reason}, bson.E{Key: "endedAt", Value: now})
	}
	res, err := s.col.UpdateOne(ctx, bson.D{
		{Key: "_id", Value: id}, {Key: "tenantID", Value: rn.TenantID}, {Key: "runnerID", Value: rn.ID},
		{Key: "lease", Value: r.Lease}, {Key: fieldState, Value: Running},
	}, append(up, bson.E{Key: "$set", Value: set}))
	if err != nil {
		return fmt.Errorf("store the report of a test job: %w", err)
	}
	if res.MatchedCount == 0 {
		return ErrNotYours
	}
	return nil
}

// Get loads a job of the tenant.
func (s *Store) Get(ctx context.Context, tenantID string, id bson.ObjectID) (*Job, error) {
	var j Job
	err := s.col.FindOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tenantID}}).Decode(&j)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, ErrNoJob
	}
	if err != nil {
		return nil, fmt.Errorf("load test job: %w", err)
	}
	return &j, nil
}

// Working returns a task of the job that rn runs now for the repo, ErrNoJob when
// there is none.
func (s *Store) Working(ctx context.Context, rn *model.Runner, id bson.ObjectID, repo string) (bson.ObjectID, error) {
	var j Job
	err := s.col.FindOne(ctx, bson.D{
		{Key: "_id", Value: id}, {Key: "tenantID", Value: rn.TenantID}, {Key: "runnerID", Value: rn.ID},
		{Key: "repo", Value: repo}, {Key: fieldState, Value: Running},
	}, options.FindOne().SetProjection(bson.D{{Key: "taskIDs", Value: 1}})).Decode(&j)
	if errors.Is(err, mongo.ErrNoDocuments) || (err == nil && len(j.TaskIDs) == 0) {
		return bson.NilObjectID, ErrNoJob
	}
	if err != nil {
		return bson.NilObjectID, fmt.Errorf("load the test job of a machine: %w", err)
	}
	return j.TaskIDs[0], nil
}
