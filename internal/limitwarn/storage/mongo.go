// Package storage keeps the last limit-warning push of each profile in MongoDB
// ("claude_limit_pushes").
package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/limitwarn"
	"iamhero.dev/pkg/mg"
)

var _ limitwarn.PushStore = (*Mongo)(nil)

// keepFor is how long a push record stays: a window is a week, so a record
// older than this belongs to a window that is long over.
const keepFor = 35 * 24 * time.Hour

// Mongo implements limitwarn.PushStore.
type Mongo struct{ coll *mongo.Collection }

// New creates the storage on the "claude_limit_pushes" collection.
func New(s *mg.Session) *Mongo { return &Mongo{coll: s.Collection("claude_limit_pushes")} }

// EnsureIndexes makes the key (one record per profile) and the expiry.
func (m *Mongo) EnsureIndexes(ctx context.Context) error {
	_, err := mg.EnsureIndexes(ctx, m.coll, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "runnerID", Value: 1}, {Key: "profile", Value: 1}},
			Options: options.Index().SetUnique(true).SetName("limit_push_key"),
		},
		{
			Keys:    bson.D{{Key: "pushedAt", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(int32(keepFor / time.Second)).SetName("limit_push_ttl"),
		},
	})
	if err != nil {
		return fmt.Errorf("claude limit push indexes: %w", err)
	}
	return nil
}

func key(tenantID, runnerID, profile string) bson.D {
	return bson.D{{Key: "tenantID", Value: tenantID}, {Key: "runnerID", Value: runnerID}, {Key: "profile", Value: profile}}
}

// Get returns the last push of the profile, or nil.
func (m *Mongo) Get(ctx context.Context, tenantID, runnerID, profile string) (*limitwarn.PushState, error) {
	var st limitwarn.PushState
	err := m.coll.FindOne(ctx, key(tenantID, runnerID, profile)).Decode(&st)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // "never pushed" is a normal answer here, not a missing record
	}
	if err != nil {
		return nil, fmt.Errorf("read limit push: %w", err)
	}
	return &st, nil
}

// Claim writes next in place of prev. With no prev it inserts (a record that
// appeared meanwhile hits the unique key and loses); with one it replaces only
// if the record is still the one that was read (same push time and state).
func (m *Mongo) Claim(ctx context.Context, prev, next *limitwarn.PushState) (bool, error) {
	if prev == nil {
		_, err := m.coll.InsertOne(ctx, *next)
		if mongo.IsDuplicateKeyError(err) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("claim limit push: %w", err)
		}
		return true, nil
	}
	return m.swap(ctx, matchRecord(prev), next, prev.TenantID, prev.RunnerID, prev.Profile)
}

// matchRecord is the filter that finds the record exactly as it was read: by
// its token, or, for a record written before tokens existed (no token field),
// by its state and push time. Without the second form such a record could
// never be replaced and would block the profile's pushes until it expired.
func matchRecord(r *limitwarn.PushState) bson.D {
	if r.Token != "" {
		return bson.D{{Key: "token", Value: r.Token}}
	}
	f := bson.D{{Key: "token", Value: nil}, {Key: "pushedAt", Value: r.PushedAt}}
	if r.State == "" {
		// older still: no state (a record put back by Release holds an empty one)
		return append(f, bson.E{Key: "state", Value: bson.D{{Key: "$in", Value: bson.A{nil, ""}}}})
	}
	return append(f, bson.E{Key: "state", Value: r.State})
}

// swap replaces the profile's record when it still matches extra (a token).
func (m *Mongo) swap(ctx context.Context, extra bson.D, with *limitwarn.PushState, tenantID, runnerID, profile string) (bool, error) {
	res, err := m.coll.ReplaceOne(ctx, append(key(tenantID, runnerID, profile), extra...), *with)
	if err != nil {
		return false, fmt.Errorf("replace limit push: %w", err)
	}
	return res.MatchedCount == 1, nil
}

// MarkSent moves the claimed record to "sent".
func (m *Mongo) MarkSent(ctx context.Context, c *limitwarn.PushState) error {
	_, err := m.coll.UpdateOne(ctx,
		append(key(c.TenantID, c.RunnerID, c.Profile), bson.E{Key: "token", Value: c.Token}, bson.E{Key: "state", Value: limitwarn.StateSending}),
		bson.D{{Key: "$set", Value: bson.D{{Key: "state", Value: limitwarn.StateSent}}}})
	if err != nil {
		return fmt.Errorf("mark limit push sent: %w", err)
	}
	return nil
}

// Release puts prev back, or removes the record when there was none; it only
// touches the record still claimed by this push.
func (m *Mongo) Release(ctx context.Context, prev, c *limitwarn.PushState) error {
	mine := bson.D{{Key: "token", Value: c.Token}, {Key: "state", Value: limitwarn.StateSending}}
	if prev == nil {
		_, err := m.coll.DeleteOne(ctx, append(key(c.TenantID, c.RunnerID, c.Profile), mine...))
		if err != nil {
			return fmt.Errorf("release limit push: %w", err)
		}
		return nil
	}
	if _, err := m.swap(ctx, mine, prev, c.TenantID, c.RunnerID, c.Profile); err != nil {
		return fmt.Errorf("release limit push: %w", err)
	}
	return nil
}
