package storage

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/mg"
)

// recordCaller binds the session to the token of its first event and records
// what its MCP calls are named. The condition is in the write itself, so of
// two first events with different tokens only one gets the session. A session
// that is another token's is left as it is; that is not an error.
func (s *MongoStorage) recordCaller(ctx context.Context, u *model.SessionUpdate) error {
	if u.TokenID == "" {
		return nil
	}
	filter := mg.MustWithOwner(ctx, bson.D{
		{Key: fieldSessionID, Value: u.SessionID},
		// null also matches a session without the field.
		{Key: "tokenID", Value: bson.D{{Key: "$in", Value: bson.A{nil, u.TokenID}}}},
	})
	update := bson.D{{Key: "$set", Value: bson.D{{Key: "tokenID", Value: u.TokenID}}}}
	if u.MCPCaller != "" {
		update = append(update, bson.E{Key: "$addToSet", Value: bson.D{{Key: fieldMCPCallers, Value: u.MCPCaller}}})
	}
	if _, err := s.sessions.UpdateOne(ctx, filter, update); err != nil {
		return fmt.Errorf("record the token of agent session: %w", err)
	}
	return nil
}

// RunsAnother reports whether another open session of the person runs in the
// process of caller now. One that went on in a newer process does not; one that
// never said where it runs may.
func (s *MongoStorage) RunsAnother(ctx context.Context, caller, sessionID string) (bool, error) {
	_, err := s.oneSession(ctx, bson.D{
		{Key: fieldMCPCallers, Value: caller},
		{Key: fieldSessionID, Value: bson.D{{Key: "$ne", Value: sessionID}}},
		{Key: "closed", Value: bson.D{{Key: "$ne", Value: true}}},
		{Key: "process.pid", Value: bson.D{{Key: "$in", Value: bson.A{nil, model.CallerPID(caller)}}}},
	})
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return false, nil
	}
	return err == nil, err
}
