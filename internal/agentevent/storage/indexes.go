package storage

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// EnsureIndexes creates the indexes of both collections.
func (s *MongoStorage) EnsureIndexes(ctx context.Context) error {
	events := []mongo.IndexModel{
		// "What did this session do", newest last.
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}, {Key: fieldReceivedAt, Value: 1}}},
		// "What happened on this task".
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldTaskID, Value: 1}, {Key: fieldReceivedAt, Value: 1}}},
		// "What did this project's rules catch".
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProjectID, Value: 1}, {Key: fieldReceivedAt, Value: 1}}},
		// TTL: removes raw events when expireAt passes. expireAfterSeconds 0
		// means "at expireAt itself"; events linked to a task have no
		// expireAt and are never removed.
		{
			Keys:    bson.D{{Key: fieldExpireAt, Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(0),
		},
	}
	if _, err := mg.EnsureIndexes(ctx, s.events, events); err != nil {
		return fmt.Errorf("ensure agent event indexes: %w", err)
	}
	sessions := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// "Which sessions work on this task".
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldTaskID, Value: 1}}},
		// The tenant-wide sessions list, newest first.
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldLastEventAt, Value: -1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.sessions, sessions); err != nil {
		return fmt.Errorf("ensure agent session indexes: %w", err)
	}
	intervals := []mongo.IndexModel{
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}, {Key: "from", Value: 1}}},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldTaskID, Value: 1}, {Key: "from", Value: 1}}},
		// "Which sessions held a task of this project" (anchored key pattern).
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldTaskKey, Value: 1}, {Key: "from", Value: 1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.intervals, intervals); err != nil {
		return fmt.Errorf("ensure agent session interval indexes: %w", err)
	}
	transcripts := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// TTL for transcripts of sessions no task ever claimed; a linked
		// transcript has no expireAt and stays.
		{
			Keys:    bson.D{{Key: fieldExpireAt, Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(0),
		},
	}
	if _, err := mg.EnsureIndexes(ctx, s.transcripts, transcripts); err != nil {
		return fmt.Errorf("ensure agent transcript indexes: %w", err)
	}
	routes := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: "kind", Value: 1}, {Key: "pattern", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProjectID, Value: 1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.routes, routes); err != nil {
		return fmt.Errorf("ensure agent route indexes: %w", err)
	}
	return nil
}
