package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/pkg/mg"
)

// RecentForSessions keeps the newest limit messages per session in one query.
func (s *Mongo) RecentForSessions(ctx context.Context, sessionIDs []string, limit int) (map[string][]agentmsg.Message, error) {
	out := make(map[string][]agentmsg.Message, len(sessionIDs))
	if len(sessionIDs) == 0 || limit <= 0 {
		return out, nil
	}
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: sessionIDs}}}, listed()})
	order := bson.D{{Key: fieldSessionID, Value: 1}, {Key: fieldCreatedAt, Value: -1}, {Key: "_id", Value: -1}}
	first := bson.D{{Key: "$firstN", Value: bson.D{{Key: "input", Value: "$$ROOT"}, {Key: "n", Value: limit}}}}
	group := bson.D{{Key: "_id", Value: "$" + fieldSessionID}, {Key: "messages", Value: first}}
	cur, err := s.coll.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$match", Value: filter}},
		{{Key: "$sort", Value: order}},
		{{Key: "$group", Value: group}},
	})
	if err != nil {
		return nil, fmt.Errorf("list recent session messages: %w", err)
	}
	var rows []struct {
		SessionID string             `bson:"_id"`
		Messages  []agentmsg.Message `bson:"messages"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return nil, fmt.Errorf("decode recent session messages: %w", err)
	}
	for _, row := range rows {
		out[row.SessionID] = row.Messages
	}
	return out, nil
}
