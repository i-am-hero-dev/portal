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
)

var _ agentevent.UploadStorage = (*MongoStorage)(nil)

// uploadsCollection holds transcript bodies waiting to be cleaned. Nothing
// but the cleaning job reads it.
const uploadsCollection = "agent_transcript_uploads"

// PutUpload stores u as a new upload of its session. Uploads of one session
// do not replace each other: a body that turns out to be broken further down
// must not take a valid, still waiting upload with it. Each has its own
// cleaning job, and the transcript upsert keeps the newest result. An upload
// for another member's session is refused.
func (s *MongoStorage) PutUpload(ctx context.Context, u *model.TranscriptUpload) error {
	if err := s.refuseTaken(ctx, u.SessionID); err != nil {
		return err
	}
	u.Version = bson.NewObjectID()
	doc := bson.D{
		{Key: fieldSessionID, Value: u.SessionID},
		{Key: "ownerID", Value: mg.OwnerOf(ctx)},
		{Key: "version", Value: u.Version},
		{Key: "machine", Value: u.Machine},
		{Key: "body", Value: u.Body},
		{Key: "gzip", Value: u.Gzip},
		{Key: "base", Value: u.Base},
		{Key: "uploadedAt", Value: u.UploadedAt},
	}
	if _, err := s.uploads.InsertOne(ctx, mg.MustWithTenant(ctx, doc)); err != nil {
		return fmt.Errorf("store transcript upload: %w", err)
	}
	return nil
}

// FindUpload returns the upload of the session with that version.
func (s *MongoStorage) FindUpload(ctx context.Context, sessionID string, version bson.ObjectID) (*model.TranscriptUpload, error) {
	var out model.TranscriptUpload
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: "version", Value: version}})
	err := s.uploads.FindOne(ctx, filter).Decode(&out)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, agentevent.ErrUploadNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find transcript upload: %w", err)
	}
	return &out, nil
}

// DeleteUpload removes the upload of the session with that version.
func (s *MongoStorage) DeleteUpload(ctx context.Context, sessionID string, version bson.ObjectID) error {
	filter := mg.MustWithOwner(ctx, bson.D{{Key: fieldSessionID, Value: sessionID}, {Key: "version", Value: version}})
	if _, err := s.uploads.DeleteOne(ctx, filter); err != nil {
		return fmt.Errorf("delete transcript upload: %w", err)
	}
	return nil
}
