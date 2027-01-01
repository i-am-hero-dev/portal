package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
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
		// The newest plugin build of one machine.
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldMachine, Value: 1}, {Key: fieldLastEventAt, Value: -1}}},
		// The session an MCP call comes from.
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldMCPCallers, Value: 1}, {Key: fieldLastEventAt, Value: -1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.sessions, sessions); err != nil {
		return fmt.Errorf("ensure agent session indexes: %w", err)
	}
	// Replaced by the one on mcpCallers.
	if err := mg.DropIndex(ctx, s.sessions, "tenantID_1_mcpSessions_1_lastEventAt_-1"); err != nil {
		return fmt.Errorf("drop old agent session index: %w", err)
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
		// "Which usage is new" (UsageChanged).
		{Keys: bson.D{{Key: "updatedAt", Value: 1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.transcripts, transcripts); err != nil {
		return fmt.Errorf("ensure agent transcript indexes: %w", err)
	}
	// Uploads were once one per session; that unique index would refuse a
	// second upload of a session.
	if err := s.uploads.Indexes().DropOne(ctx, "tenantID_1_sessionID_1"); err != nil && !isMissingIndex(err) {
		return fmt.Errorf("drop old agent transcript upload index: %w", err)
	}
	uploads := []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "tenantID", Value: 1}, {Key: fieldSessionID, Value: 1}, {Key: "version", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		// An upload nobody cleaned goes after model.UploadRetention.
		{
			Keys:    bson.D{{Key: "uploadedAt", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(int32(model.UploadRetention.Seconds())),
		},
	}
	if _, err := mg.EnsureIndexes(ctx, s.uploads, uploads); err != nil {
		return fmt.Errorf("ensure agent transcript upload indexes: %w", err)
	}
	projectSessions := []mongo.IndexModel{
		// The project page's list, newest first.
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldOwner, Value: 1}, {Key: fieldProjectID, Value: 1}, {Key: fieldLast, Value: -1}}},
		// The list goes back as far as raw events are kept.
		{
			Keys:    bson.D{{Key: fieldLast, Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(int32(model.RawRetention.Seconds())),
		},
	}
	if _, err := mg.EnsureIndexes(ctx, s.projectSessions, projectSessions); err != nil {
		return fmt.Errorf("ensure project agent session indexes: %w", err)
	}
	if err := s.ensureActivityIndexes(ctx); err != nil {
		return err
	}
	routes := []mongo.IndexModel{
		{
			// A repo is in one project: a GitHub delivery must have one target.
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "pattern", Value: 1}},
			Options: options.Index().SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "kind", Value: model.RouteGitRemote}}),
		},
		{
			// One folder may serve several projects (a notes folder), and two
			// members may have the same path.
			Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "pattern", Value: 1}, {Key: "ownerID", Value: 1}, {Key: fieldProjectID, Value: 1}},
			Options: options.Index().SetUnique(true).
				SetPartialFilterExpression(bson.D{{Key: "kind", Value: model.RouteCwdPrefix}}),
		},
		{Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: fieldProjectID, Value: 1}}},
		// The one read across tenants: GitHub deliveries name a repo, not a tenant.
		{Keys: bson.D{{Key: "kind", Value: 1}, {Key: "pattern", Value: 1}}},
	}
	if _, err := mg.EnsureIndexes(ctx, s.routes, routes); err != nil {
		return fmt.Errorf("ensure agent route indexes: %w", err)
	}
	for _, old := range []string{"tenantID_1_kind_1_pattern_1", "tenantID_1_kind_1_pattern_1_ownerID_1"} {
		if err := mg.DropIndex(ctx, s.routes, old); err != nil {
			return fmt.Errorf("drop old agent route index: %w", err)
		}
	}
	return nil
}

// isMissingIndex reports that DropOne found no such index or no collection
// (Mongo codes 27 IndexNotFound, 26 NamespaceNotFound).
func isMissingIndex(err error) bool {
	var ce mongo.CommandError
	return errors.As(err, &ce) && (ce.Code == 27 || ce.Code == 26)
}
