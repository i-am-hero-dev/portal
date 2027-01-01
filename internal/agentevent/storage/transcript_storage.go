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

// listFields leaves the large arrays out of a read: the turns, and the usage
// entries, which only the usage sum reads (UsageBySessions).
var listFields = bson.D{{Key: "turns", Value: 0}, {Key: "usage", Value: 0}}

// withoutTurns is listFields for a single read.
var withoutTurns = options.FindOne().SetProjection(listFields)

// UpsertTranscript writes the transcript. The filter only matches a stored
// record that is not newer than t, so a late, older upload falls through to
// the insert, hits the unique (tenantID, sessionID) index and is ignored:
// the newer record stays. A record with only usage never replaces one with
// turns, for the same reason and in the same way. Another member's
// session is refused.
func (s *MongoStorage) UpsertTranscript(ctx context.Context, t *model.Transcript) error {
	at, err := s.putTranscript(ctx, t)
	if err != nil || at == nil {
		return err
	}
	return s.keepTokens(ctx, t, *at)
}

// putTranscript is the write of UpsertTranscript. It returns the write's place in
// the order of all of them, nil when a newer upload is already stored.
func (s *MongoStorage) putTranscript(ctx context.Context, t *model.Transcript) (*bson.Timestamp, error) {
	if err := s.refuseTaken(ctx, t.SessionID); err != nil {
		return nil, err
	}
	set, unset := transcriptFields(t)
	set = append(set, bson.E{Key: "ownerID", Value: mg.OwnerOf(ctx)})
	match := bson.D{
		{Key: fieldSessionID, Value: t.SessionID},
		{Key: "lastAt", Value: bson.D{{Key: "$lte", Value: t.LastAt}}},
	}
	if t.HasTurns() {
		set = append(set, bson.E{Key: "turns", Value: t.Turns}, bson.E{Key: "turnTimes", Value: t.TurnTimes})
	} else {
		match = append(match, bson.E{Key: "turnTimes.0", Value: bson.D{{Key: "$exists", Value: false}}})
	}
	update := transcriptUpdate(set, unset)
	filter := mg.MustWithOwner(ctx, match)
	at, err := s.writeTranscript(ctx, filter, update, true)
	if mongo.IsDuplicateKeyError(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("upsert session transcript: %w", err)
	}
	return at, nil
}

// writeTranscript updates one transcript and returns when the server did it, nil
// when none matched. The server gives every write a later time than the one before.
func (s *MongoStorage) writeTranscript(ctx context.Context, filter, update bson.D, upsert bool) (*bson.Timestamp, error) {
	update = append(update, bson.E{Key: "$currentDate", Value: bson.D{{Key: fieldWrittenAt, Value: bson.D{{Key: "$type", Value: "timestamp"}}}}})
	var out struct {
		WrittenAt bson.Timestamp `bson:"writtenAt"`
	}
	err := s.transcripts.FindOneAndUpdate(ctx, filter, update, options.FindOneAndUpdate().SetUpsert(upsert).
		SetReturnDocument(options.After).SetProjection(bson.D{{Key: fieldWrittenAt, Value: 1}})).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &out.WrittenAt, nil
}

func transcriptFields(t *model.Transcript) (set, unset bson.D) {
	set = bson.D{
		{Key: "machine", Value: t.Machine},
		{Key: "cwd", Value: t.Cwd},
		{Key: "gitRemote", Value: t.GitRemote},
		{Key: "gitBranch", Value: t.GitBranch},
		{Key: "startedAt", Value: t.StartedAt},
		{Key: "lastAt", Value: t.LastAt},
		{Key: "dropped", Value: t.Dropped},
		{Key: "source", Value: t.Source},
		{Key: "updatedAt", Value: t.UpdatedAt},
	}
	// Only an upload that carries usage writes it. While machines update,
	// one session can be uploaded by a new hook and then by an old one (no
	// usage): the old upload must not wipe the usage already stored.
	// usageThrough moves only with usage, so the work an old hook uploaded
	// after it reads as not measured; usageFrom is replaced or cleared with
	// the usage it describes.
	if t.UsageKnown {
		set = append(set, bson.E{Key: "usage", Value: t.Usage}, bson.E{Key: "usageKnown", Value: true},
			bson.E{Key: "usageThrough", Value: t.UsageThrough})
		if t.UsageFrom != nil {
			set = append(set, bson.E{Key: "usageFrom", Value: *t.UsageFrom})
		} else {
			unset = append(unset, bson.E{Key: "usageFrom", Value: ""})
		}
	}
	// expireAt is set for an unlinked session and REMOVED for a linked one.
	if t.ExpireAt != nil {
		set = append(set, bson.E{Key: fieldExpireAt, Value: *t.ExpireAt})
	} else {
		unset = append(unset, bson.E{Key: fieldExpireAt, Value: ""})
	}
	return set, unset
}

func transcriptUpdate(set, unset bson.D) bson.D {
	update := bson.D{{Key: "$set", Value: set}}
	if len(unset) > 0 {
		update = append(update, bson.E{Key: opUnset, Value: unset})
	}
	return update
}

// AppendTranscript atomically adds a cleaned suffix to the expected prefix.
func (s *MongoStorage) AppendTranscript(ctx context.Context, base model.TranscriptCursor, t *model.Transcript) (bool, error) {
	set, unset := transcriptFields(t)
	update := append(transcriptUpdate(set, unset), bson.E{Key: "$push", Value: bson.D{
		{Key: "turns", Value: bson.D{{Key: "$each", Value: t.Turns}}},
		{Key: "turnTimes", Value: bson.D{{Key: "$each", Value: t.TurnTimes}}},
	}})
	filter := mg.MustWithOwner(ctx, bson.D{
		{Key: fieldSessionID, Value: t.SessionID},
		{Key: "source.count", Value: base.Count},
		{Key: "source.digest", Value: base.Digest},
	})
	at, err := s.writeTranscript(ctx, filter, update, false)
	if err != nil {
		return false, fmt.Errorf("append session transcript: %w", err)
	}
	if at == nil {
		return false, nil
	}
	return true, s.keepTokens(ctx, t, *at)
}

// ClearTranscriptCursor asks the next hook upload for a full snapshot. A
// stale rejected job must not clear a newer cursor written in the meantime.
func (s *MongoStorage) ClearTranscriptCursor(ctx context.Context, sessionID string, cursor model.TranscriptCursor) error {
	filter := mg.MustWithOwner(ctx, bson.D{
		{Key: fieldSessionID, Value: sessionID},
		{Key: "source.count", Value: cursor.Count},
		{Key: "source.digest", Value: cursor.Digest},
	})
	_, err := s.transcripts.UpdateOne(ctx, filter, bson.D{{Key: opUnset, Value: bson.D{{Key: "source", Value: ""}}}})
	if err != nil {
		return fmt.Errorf("clear transcript cursor: %w", err)
	}
	return nil
}

// FindTranscript returns the transcript without its turns.
func (s *MongoStorage) FindTranscript(ctx context.Context, sessionID string) (*model.Transcript, error) {
	var out model.Transcript
	err := s.transcripts.FindOne(ctx, mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}}), withoutTurns).Decode(&out)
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
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: ids}}}})
	cur, err := s.transcripts.Find(ctx, filter, options.Find().SetProjection(listFields))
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
	// A $slice alone still returns every other field: leave the usage out.
	proj := bson.D{{Key: "turns", Value: bson.D{{Key: "$slice", Value: bson.A{from, n}}}}, {Key: "usage", Value: 0}}
	var out model.Transcript
	err := s.transcripts.FindOne(ctx, mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}}),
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
	cur, err := s.sessions.Find(ctx, mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: bson.D{{Key: "$in", Value: ids}}}}))
	if err != nil {
		return nil, fmt.Errorf("find agent sessions: %w", err)
	}
	var out []model.Session
	if err := cur.All(ctx, &out); err != nil {
		return nil, fmt.Errorf("decode agent sessions: %w", err)
	}
	return out, nil
}
