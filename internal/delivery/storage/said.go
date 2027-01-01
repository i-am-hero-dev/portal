package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// saidTTL is how long a "this was said" key is kept. A PR head is judged
// within hours; the keys only have to outlive retries and late events.
const saidTTL = 90 * 24 * time.Hour

// Said keeps one row per comment the auto-merge gate has put on a task, so a
// comment is made at most once per key even when two runs race (a PR's own
// workflow and a wake-up from another PR). The unique index is the lock: a
// row is inserted before the comment, and only its owner deletes it again.
// It is a separate collection, not a field of the delivery record, because
// the record is replaced whole by Save and would drop or resurrect keys.
type Said struct{ coll *mongo.Collection }

// NewSaid creates the storage on the session's database.
func NewSaid(ses *mg.Session) *Said { return &Said{coll: ses.Collection("task_comment_keys")} }

// EnsureIndexes: unique per (tenant, task, key); old rows expire.
func (s *Said) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{{
		Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "key", Value: 1}},
		Options: options.Index().SetUnique(true),
	}, {
		Keys:    bson.D{{Key: "at", Value: 1}},
		Options: options.Index().SetExpireAfterSeconds(int32(saidTTL / time.Second)),
	}}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure comment key indexes: %w", err)
	}
	return nil
}

// Reserve claims the key for the task. It reports false when somebody
// already holds it (said before, or being said right now). After an error the row may be
// there and only the answer lost: it is taken away by its id, or nobody would ever say it.
func (s *Said) Reserve(ctx context.Context, taskID bson.ObjectID, key string) (bool, error) {
	tid := tenant.Get(ctx)
	if tid == "" {
		return false, errx.Unauthorized("no tenant in the context")
	}
	id := bson.NewObjectID()
	row := bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tid}, {Key: "taskID", Value: taskID}, {Key: "key", Value: key}, {Key: "at", Value: utc.Now()}}
	if _, err := s.coll.InsertOne(ctx, row); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			return false, nil
		}
		err = fmt.Errorf("reserve comment key: %w", err)
		if _, derr := s.coll.DeleteOne(context.WithoutCancel(ctx), bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tid}}); derr != nil {
			err = errors.Join(err, fmt.Errorf("take its row away: %w", derr))
		}
		return false, err
	}
	return true, nil
}

// Release gives the key back after the comment failed, so a retry can say it.
func (s *Said) Release(ctx context.Context, taskID bson.ObjectID, key string) error {
	tid := tenant.Get(ctx)
	if tid == "" {
		return errx.Unauthorized("no tenant in the context")
	}
	filter := bson.D{{Key: "tenantID", Value: tid}, {Key: "taskID", Value: taskID}, {Key: "key", Value: key}}
	if _, err := s.coll.DeleteOne(ctx, filter); err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return fmt.Errorf("release comment key: %w", err)
	}
	return nil
}
