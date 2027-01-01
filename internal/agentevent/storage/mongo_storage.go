// Package storage persists agent events and sessions in MongoDB.
package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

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
	fieldMachine    = "machine"
	fieldMCPCallers = "mcpCallers"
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
	uploads     *mongo.Collection
	routes      *mongo.Collection
	// projectSessions sums the routed events by project and session.
	projectSessions *mongo.Collection
	// activity counts the events of a session by minute.
	activity *mongo.Collection
}

// NewMongoStorage creates the storage on the two collections.
func NewMongoStorage(session *mg.Session) *MongoStorage {
	return &MongoStorage{
		events:      session.Collection(eventsCollection),
		sessions:    session.Collection(sessionsCollection),
		intervals:   session.Collection(intervalsCollection),
		transcripts: session.Collection(transcriptsCollection),
		uploads:     session.Collection(uploadsCollection),
		routes:      session.Collection(routesCollection),

		projectSessions: session.Collection(projectSessionsCollection),
		activity:        session.Collection(activityCollection),
	}
}

// InsertEvent stores one event for the tenant in ctx, then counts a routed one
// for its project and any on the activity strip of its session: an event that
// was not stored is never counted.
func (s *MongoStorage) InsertEvent(ctx context.Context, e *model.Event) error {
	e.TenantID, e.OwnerID = tenant.MustGet(ctx), mg.OwnerOf(ctx)
	if _, err := s.events.InsertOne(ctx, e); err != nil {
		return fmt.Errorf("insert agent event: %w", err)
	}
	return errors.Join(s.countForProjects(ctx, e), s.countActivity(ctx, e))
}

// FindSession returns the session document of the person.
func (s *MongoStorage) FindSession(ctx context.Context, sessionID string) (*model.Session, error) {
	return s.oneSession(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}})
}

// FindMCPSession returns the person's session whose MCP calls have this actor
// id. One claude process runs several sessions in turn (/clear), so the open
// one active last is meant: the end of the old session may be reported after
// the start of the new one.
func (s *MongoStorage) FindMCPSession(ctx context.Context, actorID string) (*model.Session, error) {
	return s.oneSession(ctx, bson.D{{Key: fieldMCPCallers, Value: actorID}, {Key: "closed", Value: bson.D{{Key: "$ne", Value: true}}}},
		options.FindOne().SetSort(bson.D{{Key: fieldLastEventAt, Value: -1}}))
}

func (s *MongoStorage) oneSession(ctx context.Context, by bson.D, opts ...options.Lister[options.FindOneOptions]) (*model.Session, error) {
	var out model.Session
	err := s.sessions.FindOne(ctx, mg.MustWithOwner(ctx, by), opts...).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agentevent.ErrSessionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find agent session: %w", err)
	}
	return &out, nil
}
