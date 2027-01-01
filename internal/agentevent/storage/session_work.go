package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// WorkedBetween reports whether the session was given a prompt or finished a
// tool call after from, up to and with to. The end of a turn, a notification
// and the end of the session are no work.
func (s *MongoStorage) WorkedBetween(ctx context.Context, sessionID string, from, to time.Time) (bool, error) {
	err := s.events.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{
		{Key: fieldSessionID, Value: sessionID},
		{Key: fieldReceivedAt, Value: bson.D{{Key: "$gt", Value: from}, {Key: "$lte", Value: to}}},
		{Key: "hookEvent", Value: bson.D{{Key: "$in", Value: bson.A{model.HookPostToolUse, "UserPromptSubmit"}}}},
	}), options.FindOne().SetProjection(bson.D{{Key: "_id", Value: 1}})).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("find the session's work: %w", err)
	}
	return true, nil
}

// SessionOfActor is the session whose MCP calls had this actor id at that time,
// also one that is closed by now; "" = no session is known to have it.
func (s *MongoStorage) SessionOfActor(ctx context.Context, actorID string, at time.Time) (string, error) {
	var got model.Session
	err := s.sessions.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{
		byActor(actorID), {Key: "createdAt", Value: bson.D{{Key: "$lte", Value: at}}},
	}), options.FindOne().SetSort(bson.D{{Key: fieldLastEventAt, Value: -1}}).SetProjection(bson.D{{Key: fieldSessionID, Value: 1}})).Decode(&got)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find the session of an actor: %w", err)
	}
	return got.SessionID, nil
}

// SessionsOfActor lists the sessions that had this actor id and were alive at some time
// from from to to: a process keeps its id when it starts a new session.
func (s *MongoStorage) SessionsOfActor(ctx context.Context, actorID string, from, to time.Time) ([]string, error) {
	cur, err := s.sessions.Find(ctx, mg.MustWithTenant(ctx, bson.D{
		byActor(actorID), {Key: "createdAt", Value: bson.D{{Key: "$lte", Value: to}}},
		{Key: fieldLastEventAt, Value: bson.D{{Key: "$gte", Value: from}}},
	}), options.Find().SetSort(bson.D{{Key: "createdAt", Value: 1}}).SetProjection(bson.D{{Key: fieldSessionID, Value: 1}}))
	if err != nil {
		return nil, fmt.Errorf("list the sessions of an actor: %w", err)
	}
	var got []model.Session
	if err := cur.All(ctx, &got); err != nil {
		return nil, fmt.Errorf("decode the sessions of an actor: %w", err)
	}
	out := make([]string, len(got))
	for i := range got {
		out[i] = got[i].SessionID
	}
	return out, nil
}

// byActor matches the sessions whose hooks named this actor id. Codex and Pi are named by
// the session id itself.
func byActor(actorID string) bson.E {
	or := bson.A{bson.D{{Key: fieldMCPCallers, Value: actorID}}}
	if _, name, ok := strings.Cut(actorID, "#"); ok && name != "" {
		or = append(or, bson.D{{Key: fieldSessionID, Value: name}})
	}
	return bson.E{Key: "$or", Value: or}
}
