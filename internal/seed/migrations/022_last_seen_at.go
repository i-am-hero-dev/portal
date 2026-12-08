package migrations

import (
	"context"

	"iamhero.dev/internal/seed"
)

// LastSeenAt documents the addition of the lastSeenAt field to User documents.
// MongoDB is schemaless so no migration is needed — existing users will have
// nil lastSeenAt, and callers fall back to createdAt for those users.
func LastSeenAt() seed.Migration {
	return seed.Migration{
		Version:     22,
		Description: "document lastSeenAt field on users",
		Database:    "mongodb",
		Up: func(_ context.Context) error {
			// No-op: MongoDB is schemaless. The lastSeenAt field is added
			// to the User struct and will be nil for existing documents.
			// Callers (absence detection) fall back to CreatedAt when nil.
			return nil
		},
	}
}
