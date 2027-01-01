package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// sessionPending matches the direct messages still waiting for a session;
// one older than agentmsg.DirectTTL has expired and is left out.
func sessionPending(ctx context.Context, sessionID string) bson.D {
	now := utc.Now()
	return mg.MustWithOwner(ctx, append(bson.D{
		{Key: "sessionID", Value: sessionID},
		{Key: fieldAckAt, Value: bson.D{{Key: opExists, Value: false}}},
		{Key: fieldCreatedAt, Value: bson.D{{Key: "$gt", Value: now.Add(-agentmsg.DirectTTL)}}},
	}, notHeld(now)...))
}

// PendingForSession returns unacked direct messages of a session, oldest first.
func (s *Mongo) PendingForSession(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error) {
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: 1}, {Key: "_id", Value: 1}}).SetLimit(int64(limit))
	return s.find(ctx, sessionPending(ctx, sessionID), opts)
}

// RecentForSession returns the newest direct messages of a session. _id
// breaks ties: two messages sent in the same millisecond keep their order.
func (s *Mongo) RecentForSession(ctx context.Context, sessionID string, limit int) ([]agentmsg.Message, error) {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: "sessionID", Value: sessionID}, listed()})
	opts := options.Find().SetSort(bson.D{{Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}).SetLimit(int64(limit))
	return s.find(ctx, filter, opts)
}

// CountReplies counts the session's replies since a time (the per-session
// reply limit); it uses the (tenantID, sessionID, createdAt) index.
func (s *Mongo) CountReplies(ctx context.Context, sessionID string, since time.Time) (int64, error) {
	filter := mg.MustWithOwner(ctx, bson.D{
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

// TakeDirect implements agentmsg.Storage: one write decides between a pull, a lease and a recall.
func (s *Mongo) TakeDirect(ctx context.Context, sessionID string, id bson.ObjectID, via string, at time.Time) (*agentmsg.Message, error) {
	filter := append(sessionPending(ctx, sessionID), bson.E{Key: "_id", Value: id})
	var m agentmsg.Message
	err := s.coll.FindOneAndUpdate(ctx, filter, bson.D{{Key: "$set", Value: bson.D{
		{Key: "deliveredAt", Value: at}, {Key: "deliveredVia", Value: via}, {Key: fieldAckAt, Value: at},
	}}}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&m)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("take direct message: %w", err)
	}
	return &m, nil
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
