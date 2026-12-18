package storage

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/mg"
)

var _ runner.RunLogStorage = (*RunLogStorage)(nil)

// RunLogStorage implements runner.RunLogStorage on "agent_run_logs".
type RunLogStorage struct {
	coll *mongo.Collection
}

// NewRunLogStorage creates the storage.
func NewRunLogStorage(session *mg.Session) *RunLogStorage {
	return &RunLogStorage{coll: session.Collection("agent_run_logs")}
}

// Append adds text to the run's log in one atomic update, so two chunks
// arriving together cannot lose one. The update is a pipeline: it
// concatenates and cuts the string on the server (a read-modify-write in Go
// would race). $substrCP cuts by code point, never inside a UTF-8 character.
// The chunk goes in as $literal: text that starts with "$" must not be read
// as a field path.
func (s *RunLogStorage) Append(ctx context.Context, tenantID string, runID, taskID bson.ObjectID, text string, replace bool, now time.Time) error {
	keep := model.LogKeepRunes
	lit := bson.D{{Key: "$literal", Value: text}}
	var all any = bson.D{{Key: "$concat", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$text", ""}}}, lit}}}
	total := any(bson.D{{Key: "$add", Value: bson.A{bson.D{{Key: "$ifNull", Value: bson.A{"$total", 0}}}, utf8.RuneCountInString(text)}}})
	if replace {
		all = lit
		total = utf8.RuneCountInString(text)
	}
	cut := bson.D{{Key: "$let", Value: bson.D{
		{Key: "vars", Value: bson.D{{Key: "all", Value: all}}},
		{Key: "in", Value: bson.D{{Key: "$substrCP", Value: bson.A{
			"$$all",
			bson.D{{Key: "$max", Value: bson.A{0, bson.D{{Key: "$subtract", Value: bson.A{bson.D{{Key: "$strLenCP", Value: "$$all"}}, keep}}}}}},
			keep,
		}}}},
	}}}
	update := mongo.Pipeline{{{Key: "$set", Value: bson.D{
		{Key: "taskID", Value: taskID}, {Key: "text", Value: cut}, {Key: "total", Value: total},
		{Key: "updatedAt", Value: now}, {Key: "expiresAt", Value: now.Add(model.LogTTL)},
	}}}}
	_, err := s.coll.UpdateOne(ctx, bson.D{{Key: "_id", Value: runID}, {Key: "tenantID", Value: tenantID}}, update, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("append run log: %w", err)
	}
	return nil
}

// Get returns the log of a run of the tenant.
func (s *RunLogStorage) Get(ctx context.Context, tenantID string, runID bson.ObjectID) (*model.RunLog, error) {
	var l model.RunLog
	err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: runID}, {Key: "tenantID", Value: tenantID}}).Decode(&l)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, runner.ErrNoRunLog
	}
	if err != nil {
		return nil, fmt.Errorf("get run log: %w", err)
	}
	return &l, nil
}

// EnsureIndexes: the TTL index that removes a log 14 days after its last
// chunk (expireAfterSeconds 0 = at the time in expiresAt).
func (s *RunLogStorage) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, s.coll, []mongo.IndexModel{
		{Keys: bson.D{{Key: "expiresAt", Value: 1}}, Options: options.Index().SetName("run_log_ttl").SetExpireAfterSeconds(0)},
	})
	if err != nil {
		return fmt.Errorf("run log indexes: %w", err)
	}
	return nil
}
