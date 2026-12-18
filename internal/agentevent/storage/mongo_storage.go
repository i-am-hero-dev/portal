// Package storage persists agent events and sessions in MongoDB.
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

var _ agentevent.Storage = (*MongoStorage)(nil)

// Field names used by several queries and indexes.
const (
	fieldSessionID  = "sessionID"
	fieldTaskID     = "taskID"
	fieldTaskKey    = "taskKey"
	fieldReceivedAt = "receivedAt"
	fieldExpireAt   = "expireAt" // TTL field; absent = kept forever
)

// opExists is the MongoDB operator that tests for a field's presence.
const opExists = "$exists"

const (
	eventsCollection   = "agent_events"
	sessionsCollection = "agent_sessions"
	// intervals say which task a session worked on and when;
	// transcripts hold the compact conversation of a session.
	intervalsCollection   = "agent_session_tasks"
	transcriptsCollection = "agent_transcripts"
)

// routes (agent_routes) are the routing rules of the global hook mode.

// MongoStorage implements agentevent.Storage. The ingest endpoint sits behind
// RequireAuth, so the tenant is always set (MustWithTenant).
type MongoStorage struct {
	events   *mongo.Collection
	sessions *mongo.Collection
	// intervals and transcripts: see the collection names above.
	intervals   *mongo.Collection
	transcripts *mongo.Collection
	routes      *mongo.Collection
}

// NewMongoStorage creates the storage on the two collections.
func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{
		events:      session.Collection(eventsCollection),
		sessions:    session.Collection(sessionsCollection),
		intervals:   session.Collection(intervalsCollection),
		transcripts: session.Collection(transcriptsCollection),
		routes:      session.Collection(routesCollection),
	}
}

// InsertEvent stores one event for the tenant in ctx.
func (s *MongoStorage) InsertEvent(ctx context.Context, e *model.Event) error {
	e.TenantID = tenant.MustGet(ctx)
	if _, err := s.events.InsertOne(ctx, e); err != nil {
		return fmt.Errorf("insert agent event: %w", err)
	}
	return nil
}

// FindSession returns the session document of the tenant.
func (s *MongoStorage) FindSession(ctx context.Context, sessionID string) (*model.Session, error) {
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
	var out model.Session
	err := s.sessions.FindOne(ctx, filter).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agentevent.ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find agent session: %w", err)
	}
	return &out, nil
}
