package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

func sessionPending(ctx context.Context, sessionID string) bson.D {
	return mg.MustWithTenant(ctx, append(bson.D{
		{Key: "sessionID", Value: sessionID},
		{Key: fieldAckAt, Value: bson.D{{Key: opExists, Value: false}}},
	}, notHeld(utc.Now())...))
}

// PendingForSession returns unacked direct messages of a session, oldest first.
func (s *Mongo) PendingForSession(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error) {
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit))
	return s.find(ctx, sessionPending(ctx, sessionID), opts)
}

// RecentForSession returns the newest direct messages of a session. _id
// breaks ties: two messages sent in the same millisecond keep their order.
func (s *Mongo) RecentForSession(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: "sessionID", Value: sessionID}})
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).SetLimit(int64(limit))
	return s.find(ctx, filter, opts)
}

// CountReplies counts the session's replies since a time (the per-session
// reply limit); it uses the (tenantID, sessionID, createdAt) index.
func (s *Mongo) CountReplies(ctx context.Context, sessionID string, since time.Time) (int64, error) {
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: "sessionID", Value: sessionID},
		{Key: fieldCreatedAt, Value: bson.D{{Key: "$gte", Value: since}}},
		{Key: "kind", Value: agentmsg.KindReply},
	})
	n, err := s.coll.CountDocuments(ctx, filter)
	if err != nil {
		return 0, fmt.Errorf("count session replies: %w", err)
	}
	return n, nil
}

// AckSession acks the given direct messages of a session and records the
// delivery time on those not delivered yet (shown to the model = read).
func (s *Mongo) AckSession(ctx context.Context, sessionID string, ids []bson.ObjectID, at time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	filter := append(sessionPending(ctx, sessionID), bson.E{Key: "_id", Value: bson.D{{Key: "$in", Value: ids}}})
	res, err := s.coll.UpdateMany(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldAckAt, Value: at}}}})
	if err != nil {
		return 0, fmt.Errorf("ack session messages: %w", err)
	}
	return res.ModifiedCount, nil
}

func (s *Mongo) find(ctx context.Context, filter bson.D, opts *options.FindOptionsBuilder) ([]agentmsg.Message, error) {
	cur, err := s.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("find session messages: %w", err)
	}
	var out []agentmsg.Message
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode session messages: %w", err)
	}
	return out, nil
}
