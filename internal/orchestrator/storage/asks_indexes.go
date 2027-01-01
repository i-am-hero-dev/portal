package storage

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/mg"
)

// askRounds is how often the older asks are cleaned away before a start gives up: a hub
// of the version before writes them until it stops.
const askRounds = 5

// EnsureIndexes: one ask per session, which goes away by itself. There was one per project
// and session before: of those the newest stays.
func (s *Asks) EnsureIndexes(ctx context.Context) error {
	var err error
	for range askRounds {
		_, err = mg.EnsureIndexes(ctx, s.asks, []mongo.IndexModel{
			{Keys: bson.D{{Key: fieldTenant, Value: 1}, {Key: fieldSession, Value: 1}}, Options: options.Index().SetUnique(true)},
			{Keys: bson.D{{Key: "at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(int32(keepAsks / time.Second))},
		})
		if err == nil {
			err = mg.DropIndex(ctx, s.asks, "tenantID_1_projectID_1_sessionID_1")
			break
		}
		if !mongo.IsDuplicateKeyError(err) {
			break
		}
		if cerr := s.keepNewest(ctx); cerr != nil {
			return cerr
		}
	}
	if err != nil {
		return fmt.Errorf("orchestrator ask indexes: %w", err)
	}
	return nil
}

// keepNewest deletes all asks of a session but its newest, for every tenant. One that was
// replaced since it was read stays for the next round.
func (s *Asks) keepNewest(ctx context.Context) error {
	cur, err := s.asks.Aggregate(ctx, mongo.Pipeline{
		{{Key: "$sort", Value: bson.D{{Key: "at", Value: -1}, {Key: fieldID, Value: -1}}}},
		{{Key: "$group", Value: bson.D{
			{Key: fieldID, Value: bson.D{{Key: "tenant", Value: "$" + fieldTenant}, {Key: "session", Value: "$" + fieldSession}}},
			{Key: "asks", Value: bson.D{{Key: "$push", Value: bson.D{{Key: "id", Value: "$" + fieldID}, {Key: "at", Value: "$at"}}}}},
		}}},
		{{Key: "$match", Value: bson.D{{Key: "asks.1", Value: bson.D{{Key: opExists, Value: true}}}}}},
	})
	if err != nil {
		return fmt.Errorf("find sessions with several requests for work: %w", err)
	}
	var sessions []struct {
		Asks []struct {
			ID bson.ObjectID `bson:"id"`
			At time.Time     `bson:"at"`
		} `bson:"asks"`
	}
	if err = cur.All(ctx, &sessions); err != nil {
		return fmt.Errorf("decode sessions with several requests for work: %w", err)
	}
	for i := range sessions {
		for _, old := range sessions[i].Asks[1:] {
			if _, err = s.asks.DeleteOne(ctx, bson.D{{Key: fieldID, Value: old.ID}, {Key: "at", Value: old.At}}); err != nil {
				return fmt.Errorf("delete an older request for work: %w", err)
			}
		}
	}
	return nil
}
