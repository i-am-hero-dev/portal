package seed

import (
	"context"
	"time"
)

// Migration represents a single database migration.
type Migration struct {
	Version     int
	Description string
	Database    string // "mongodb" or "redis"; defaults to "mongodb" if empty
	Up          func(ctx context.Context) error
}

func (m Migration) db() string {
	if m.Database == "" {
		return "mongodb"
	}
	return m.Database
}

// appliedMigration tracks a migration that has been executed.
type appliedMigration struct {
	Version     int       `bson:"version"`
	Description string    `bson:"description"`
	Database    string    `bson:"database"`
	AppliedAt   time.Time `bson:"appliedAt"`
	Duration    string    `bson:"duration"`
	Status      string    `bson:"status"` // "success" or "failed"
	Error       string    `bson:"error,omitempty"`
}
