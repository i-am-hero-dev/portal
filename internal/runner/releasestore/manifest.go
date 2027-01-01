// Package releasestore keeps the last available runner manifest in MongoDB.
package releasestore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/runner/release"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

const manifestID = "latest"

type Store struct{ coll *mongo.Collection }

func New(ses *mg.Session) *Store { return &Store{coll: ses.Collection("runner_release_manifests")} }

// Read is the only manifest read used by the runner HTTP endpoints.
func (s *Store) Read(ctx context.Context) (*release.Manifest, error) {
	var doc struct {
		Bytes []byte `bson:"bytes"`
	}
	err := s.coll.FindOne(ctx, bson.D{{Key: "_id", Value: manifestID}}).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil //nolint:nilnil // no release published yet
	}
	if err != nil {
		return nil, fmt.Errorf("read stored runner manifest: %w", err)
	}
	var manifest release.Manifest
	if err := json.Unmarshal(doc.Bytes, &manifest); err != nil {
		return nil, fmt.Errorf("decode stored runner manifest: %w", err)
	}
	return &manifest, nil
}

type Source interface {
	Get(context.Context, string) ([]byte, error)
}

// Refresh fetches and validates a new copy on the waiter. Any failure
// leaves the last successfully read manifest available.
func (s *Store) Refresh(ctx context.Context, source Source) error {
	data, err := source.Get(ctx, release.ManifestKey)
	if err != nil {
		return err
	}
	var manifest release.Manifest
	if decodeErr := json.Unmarshal(data, &manifest); decodeErr != nil {
		return fmt.Errorf("decode runner release manifest: %w", decodeErr)
	}
	if manifest.Version == "" || len(manifest.Files) == 0 {
		return errors.New("runner release manifest has no version or files")
	}
	_, err = s.coll.UpdateByID(ctx, manifestID, bson.D{{Key: "$set", Value: bson.D{
		{Key: "bytes", Value: data}, {Key: "refreshedAt", Value: utc.Now()},
	}}}, options.UpdateOne().SetUpsert(true))
	if err != nil {
		return fmt.Errorf("store runner release manifest: %w", err)
	}
	return nil
}
