// Package service counts the pace of a project from its records and stores it.
package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/pace"
	"iamhero.dev/internal/pace/model"
	"iamhero.dev/pkg/utc"
)

// Config is what the Counter needs. All fields are required.
type Config struct {
	Tasks      pace.Tasks
	Deliveries pace.Deliveries
	Rollbacks  pace.Rollbacks
	Store      pace.Store
}

// Validate checks that every field is set.
func (c *Config) Validate() error {
	if c.Tasks == nil || c.Deliveries == nil || c.Rollbacks == nil || c.Store == nil {
		return errors.New("pace: tasks, deliveries, rollbacks and store are required")
	}
	return nil
}

// Counter counts the pace of one project at a time. It reads the whole fortnight, so it
// is for the background, never for a request.
type Counter struct {
	cfg Config
	now func() time.Time
}

// New creates the counter.
func New(cfg Config) (*Counter, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Counter{cfg: cfg, now: utc.Now}, nil
}

// Count counts the project now and stores the row of today. ctx carries the tenant. It
// may run again and at the same time: the count that began last stays.
func (c *Counter) Count(ctx context.Context, projectID bson.ObjectID) error {
	// Taken before the reads: a count that began later has seen at least as much.
	at := c.now()
	since := model.Since(at)
	tasks, err := c.cfg.Tasks.MovedAroundDone(ctx, projectID, since)
	if err != nil {
		return err
	}
	ids := make([]bson.ObjectID, len(tasks))
	for i := range tasks {
		ids[i] = tasks[i].ID
	}
	deliveries, err := c.cfg.Deliveries.ByTasks(ctx, ids)
	if err != nil {
		return err
	}
	rollbacks, err := c.cfg.Rollbacks.Rollbacks(ctx, projectID, since)
	if err != nil {
		return err
	}
	return c.cfg.Store.Put(ctx, model.Count(projectID, at, tasks, deliveries, rollbacks))
}
