// Package storage keeps agent inbox messages in MongoDB (agent_messages).
package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/mg"
)

var _ agentmsg.Storage = (*Mongo)(nil)

// Mongo is the MongoDB storage of the inbox.
type Mongo struct{ coll *mongo.Collection }

// New creates the storage on the session's database.
func New(ses *mg.Session) *Mongo { return &Mongo{coll: ses.Collection("agent_messages")} }

// EnsureIndexes: pending messages of a task, and the 30-day TTL.
func (s *Mongo) EnsureIndexes(ctx context.Context) error {
	idx := []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "taskID", Value: 1}, {Key: "ackAt", Value: 1}, {Key: "createdAt", Value: 1}}},
		{Keys: bson.D{{Key: "expireAt", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(0)},
	}
	if _, err := mg.EnsureIndexes(ctx, s.coll, idx); err != nil {
		return fmt.Errorf("ensure agent message indexes: %w", err)
	}
	return nil
}

// Insert stores a message.
func (s *Mongo) Insert(ctx context.Context, m *agentmsg.Message) error {
	if _, err := s.coll.InsertOne(ctx, m); err != nil {
		return fmt.Errorf("insert agent message: %w", err)
	}
	return nil
}

func pendingFilter(ctx context.Context, taskIDs []bson.ObjectID) bson.D {
	return mg.MustWithTenant(ctx, bson.D{
		{Key: "taskID", Value: bson.D{{Key: "$in", Value: taskIDs}}},
		{Key: "ackAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})
}

// Pending returns unacked messages of the tasks, oldest first.
func (s *Mongo) Pending(ctx context.Context, taskIDs []bson.ObjectID, limit int) ([]agentmsg.Message, error) {
	if len(taskIDs) == 0 {
		return nil, nil
	}
	opts := options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}).SetLimit(int64(limit))
	cur, err := s.coll.Find(ctx, pendingFilter(ctx, taskIDs), opts)
	if err != nil {
		return nil, fmt.Errorf("find agent messages: %w", err)
	}
	var out []agentmsg.Message
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode agent messages: %w", err)
	}
	return out, nil
}

// MarkDelivered records the first channel that handed the messages over.
func (s *Mongo) MarkDelivered(ctx context.Context, ids []bson.ObjectID, via string, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}},
		{Key: "deliveredAt", Value: bson.D{{Key: "$exists", Value: false}}},
	})
	upd := bson.D{{Key: "$set", Value: bson.D{{Key: "deliveredAt", Value: at}, {Key: "deliveredVia", Value: via}}}}
	if _, err := s.coll.UpdateMany(ctx, filter, upd); err != nil {
		return fmt.Errorf("mark agent messages delivered: %w", err)
	}
	return nil
}

// Ack acks pending messages of the tasks; with ids only those.
func (s *Mongo) Ack(ctx context.Context, taskIDs, ids []bson.ObjectID, at time.Time) (int64, error) {
	if len(taskIDs) == 0 {
		return 0, nil
	}
	filter := pendingFilter(ctx, taskIDs)
	if len(ids) > 0 {
		filter = append(filter, bson.E{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}})
	}
	res, err := s.coll.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: "ackAt", Value: at}}}})
	if err != nil {
		return 0, fmt.Errorf("ack agent messages: %w", err)
	}
	return res.ModifiedCount, nil
}
