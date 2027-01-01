package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

const (
	// fieldTokens holds model.SessionTokens in a session.
	fieldTokens = "tokens"
	// fieldTokensAt is the writtenAt of the transcript the tokens are from.
	fieldTokensAt = "tokensAt"
	// fieldWrittenAt is when the server wrote the transcript last.
	fieldWrittenAt = "writtenAt"
)

// keepTokens stores on the session what the transcript written at that time used.
// An upload without usage leaves the stored sums. Two uploads can overtake each
// other between the two writes: the sums of the later transcript stay.
func (s *MongoStorage) keepTokens(ctx context.Context, t *model.Transcript, at bson.Timestamp) error {
	sum := model.TokensOf(t)
	if sum == nil {
		return nil
	}
	filter := mg.MustWithOwner(ctx, bson.D{
		{Key: fieldSessionID, Value: t.SessionID},
		{Key: fieldTokensAt, Value: bson.D{{Key: "$not", Value: bson.D{{Key: "$gte", Value: at}}}}},
	})
	if _, err := s.sessions.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldTokens, Value: sum}, {Key: fieldTokensAt, Value: at}}}}); err != nil {
		return fmt.Errorf("store session tokens: %w", err)
	}
	return nil
}

// FillSessionTokens sums the stored transcripts of every tenant into their
// sessions. For a migration: a transcript that comes in later does it itself.
func (s *MongoStorage) FillSessionTokens(ctx context.Context) (filled int, err error) {
	fields := bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}, {Key: "usage", Value: 1}, {Key: "usageKnown", Value: 1}, {Key: "usageFrom", Value: 1}, {Key: "lastAt", Value: 1}}
	cur, err := s.transcripts.Find(ctx, bson.D{{Key: "usageKnown", Value: true}}, options.Find().SetProjection(fields).SetBatchSize(10))
	if err != nil {
		return 0, fmt.Errorf("find transcripts with usage: %w", err)
	}
	defer func() { err = errors.Join(err, cur.Close(ctx)) }()
	for cur.Next(ctx) {
		var t model.Transcript
		if err = cur.Decode(&t); err != nil {
			return filled, fmt.Errorf("decode transcript usage: %w", err)
		}
		// Sums that are there came with a newer upload.
		filter := bson.D{{Key: "tenantID", Value: t.TenantID}, {Key: fieldSessionID, Value: t.SessionID}, {Key: fieldTokens, Value: bson.D{{Key: opExists, Value: false}}}}
		res, err := s.sessions.UpdateOne(ctx, filter, bson.D{{Key: "$set", Value: bson.D{{Key: fieldTokens, Value: model.TokensOf(&t)}}}})
		if err != nil {
			return filled, fmt.Errorf("fill session tokens: %w", err)
		}
		filled += int(res.ModifiedCount)
	}
	return filled, cur.Err()
}
