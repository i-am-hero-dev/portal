// Package seed provides database migration running capabilities.
package seed

import (
	"context"
	"fmt"
	"sort"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.uber.org/zap"

	"iamhero.dev/pkg/utc"
)

// Runner executes database migrations in order.
type Runner struct {
	log        *zap.Logger
	coll       *mongo.Collection
	checks     []func(ctx context.Context) error
	migrations []Migration
}

// NewRunner creates a new migration runner that tracks applied migrations
// in the given MongoDB collection. Panics if log or coll is nil.
func NewRunner(log *zap.Logger, coll *mongo.Collection) *Runner {
	if log == nil {
		panic("seed.NewRunner: log is required")
	}
	if coll == nil {
		panic("seed.NewRunner: coll is required")
	}
	return &Runner{
		log:  log,
		coll: coll,
	}
}

// Register adds a migration to the runner.
func (r *Runner) Register(m Migration) {
	r.migrations = append(r.migrations, m)
}

// Require adds a check that every Run starts with, also when no migration is
// pending. A check only reads, so an update it refuses has changed nothing.
func (r *Runner) Require(check func(ctx context.Context) error) {
	r.checks = append(r.checks, check)
}

// Run executes all pending migrations, skipping already-applied ones.
// Migrations are executed in version order. If a migration fails, execution
// halts and the error is returned. Failed migrations are still recorded. When a
// check of Require fails, no migration runs and nothing is recorded.
func (r *Runner) Run(ctx context.Context) error {
	for _, check := range r.checks {
		if err := check(ctx); err != nil {
			return fmt.Errorf("the update stops, no migration was run: %w", err)
		}
	}

	sort.Slice(r.migrations, func(i, j int) bool {
		return r.migrations[i].Version < r.migrations[j].Version
	})

	applied, err := r.loadApplied(ctx)
	if err != nil {
		return fmt.Errorf("load applied migrations: %w", err)
	}

	pending := r.pendingMigrations(applied)

	r.log.Info("starting migrations",
		zap.Int("total", len(r.migrations)),
		zap.Int("applied", len(applied)),
		zap.Int("pending", len(pending)),
	)

	for _, m := range pending {
		r.log.Info("running migration",
			zap.Int("version", m.Version),
			zap.String("description", m.Description),
			zap.String("database", m.db()),
		)

		start := utc.Now()
		upErr := m.Up(ctx)
		duration := time.Since(start)

		record := appliedMigration{
			Version:     m.Version,
			Description: m.Description,
			Database:    m.db(),
			AppliedAt:   utc.Now(),
			Duration:    duration.String(),
		}

		if upErr != nil {
			record.Status = "failed"
			record.Error = upErr.Error()

			if _, insertErr := r.coll.InsertOne(ctx, record); insertErr != nil {
				r.log.Error("failed to record migration failure",
					zap.Int("version", m.Version),
					zap.Error(insertErr),
				)
			}

			r.log.Error("migration failed",
				zap.Int("version", m.Version),
				zap.String("duration", duration.String()),
				zap.Error(upErr),
			)
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Description, upErr)
		}

		record.Status = "success"
		if _, err := r.coll.InsertOne(ctx, record); err != nil {
			return fmt.Errorf("record migration %d: %w", m.Version, err)
		}

		r.log.Info("migration completed",
			zap.Int("version", m.Version),
			zap.String("duration", duration.String()),
		)
	}

	r.log.Info("all migrations completed successfully")
	return nil
}

func (r *Runner) loadApplied(ctx context.Context) (map[int]bool, error) {
	cursor, err := r.coll.Find(ctx, bson.D{})
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)

	applied := make(map[int]bool)
	for cursor.Next(ctx) {
		var m appliedMigration
		if err := cursor.Decode(&m); err != nil {
			return nil, err
		}
		if m.Status != "failed" {
			applied[m.Version] = true
		}
	}
	return applied, cursor.Err()
}

func (r *Runner) pendingMigrations(applied map[int]bool) []Migration {
	var pending []Migration
	for _, m := range r.migrations {
		if !applied[m.Version] {
			pending = append(pending, m)
		}
	}
	return pending
}
