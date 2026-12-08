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
)

var _ agentevent.TranscriptStorage = (*MongoStorage)(nil)

// withoutTurns leaves the (large) turns array out of a read.
var withoutTurns = options.FindOne().SetProjection(bson.D{{Key: "turns", Value: 0}})

// UpsertTranscript writes the transcript. The filter only matches a stored
// record that is not newer than t, so a late, older upload falls through to
// the insert, hits the unique (tenantID, sessionID) index and is ignored:
// the newer record stays.
func (s *MongoStorage) UpsertTranscript(ctx context.Context, t *model.Transcript) error {
	set := bson.D{
		{Key: "machine", Value: t.Machine},
		{Key: "cwd", Value: t.Cwd},
		{Key: "gitRemote", Value: t.GitRemote},
		{Key: "gitBranch", Value: t.GitBranch},
		{Key: "startedAt", Value: t.StartedAt},
		{Key: "lastAt", Value: t.LastAt},
		{Key: "turns", Value: t.Turns},
		{Key: "turnTimes", Value: t.TurnTimes},
		{Key: "dropped", Value: t.Dropped},
		{Key: "updatedAt", Value: t.UpdatedAt},
	}
	// expireAt is set for an unlinked session and REMOVED for a linked one.
	var update bson.D
	if t.ExpireAt != nil {
		set = append(set, bson.E{Key: fieldExpireAt, Value: *t.ExpireAt})
		update = bson.D{{Key: "$set", Value: set}}
	} else {
		update = bson.D{{Key: "$set", Value: set}, {Key: "$unset", Value: bson.D{{Key: fieldExpireAt, Value: ""}}}}
	}
	filter := mg.MustWithTenant(ctx, bson.D{
		{Key: fieldSessionID, Value: t.SessionID},
		{Key: "lastAt", Value: bson.D{{Key: "$lte", Value: t.LastAt}}},
	})
	_, err := s.transcripts.UpdateOne(ctx, filter, update, options.UpdateOne().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		return nil // a newer upload is already stored
	}
	if err != nil {
		return fmt.Errorf("upsert session transcript: %w", err)
	}
	return nil
}

// FindTranscript returns the transcript without its turns.
func (s *MongoStorage) FindTranscript(ctx context.Context, sessionID string) (*model.Transcript, error) {
	var out model.Transcript
	err := s.transcripts.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}}), withoutTurns).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agentevent.ErrTranscriptNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find session transcript: %w", err)
	}
	return &out, nil
}

// TranscriptsBySessions returns the transcripts without their turns.
func (s *MongoStorage) TranscriptsBySessions(ctx context.Context, ids []string) ([]model.Transcript, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	filter := mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: ids}}}})
	cur, err := s.transcripts.Find(ctx, filter, options.Find().SetProjection(bson.D{{Key: "turns", Value: 0}}))
	if err != nil {
		return nil, fmt.Errorf("find session transcripts: %w", err)
	}
	var out []model.Transcript
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode session transcripts: %w", err)
	}
	return out, nil
}

// TurnsRange reads n turns from index `from` with a $slice projection, so a
// page of a long session does not load the whole document.
func (s *MongoStorage) TurnsRange(ctx context.Context, sessionID string, from, n int) ([]model.Turn, error) {
	proj := bson.D{{Key: "turns", Value: bson.D{{Key: "$slice", Value: bson.A{from, n}}}}}
	var out model.Transcript
	err := s.transcripts.FindOne(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}}),
		options.FindOne().SetProjection(proj)).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agentevent.ErrTranscriptNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read session turns: %w", err)
	}
	return out.Turns, nil
}

// SessionsByIDs returns the agent sessions with those ids.
func (s *MongoStorage) SessionsByIDs(ctx context.Context, ids []string) ([]model.Session, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	cur, err := s.sessions.Find(ctx, mg.MustWithTenant(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: ids}}}}))
	if err != nil {
		return nil, fmt.Errorf("find agent sessions: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode agent sessions: %w", err)
	}
	return out, nil
}
