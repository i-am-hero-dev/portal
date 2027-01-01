package migrations

import (
	"context"

	"iamhero.dev/internal/seed"
)

// UserProfileFields documents the addition of bio and preferences fields
// to the User document. MongoDB is schemaless, so no actual migration is
// needed — existing documents will return zero values for these fields.
func UserProfileFields() seed.Migration {
	return seed.Migration{
		Version:     8,
		Description: "document user profile fields (bio, preferences)",
		Database:    "mongodb",
		Up: func(_ context.Context) error {
			// No-op: MongoDB is schemaless. New fields (bio, preferences)
			// are added to the User struct and will default to zero values
			// for existing documents.
			return nil
		},
	}
}
