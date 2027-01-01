package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/storage"
)

// PipelineDefaults tells which pipeline a project's agent runs use when the
// task carries no pipeline: tag. The run defaults service implements it.
type PipelineDefaults interface {
	// DefaultPipeline returns name@vN, or "" when the project has none.
	DefaultPipeline(ctx context.Context, projectID bson.ObjectID) (string, error)
}

// SetPipelineDefaults enables the project's default pipeline. Optional: nil
// keeps every run without a tag on the built-in pipeline.
func (s *Runs) SetPipelineDefaults(d PipelineDefaults) { s.pipelines = d }

// projectPipeline is the project's default pipeline for a run whose task has
// no pipeline: tag; "" means the built-in one. The order is the owner's tag,
// then this, then the built-in pipeline. A database error is returned:
// silently running the built-in pipeline instead would skip the review the
// owner asked the project to get.
func (s *Runs) projectPipeline(ctx context.Context, projectID bson.ObjectID) (string, error) {
	if s.pipelines == nil {
		return "", nil
	}
	p, err := s.pipelines.DefaultPipeline(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("project default pipeline: %w", err)
	}
	return p, nil
}

// DefaultPipeline returns the project's default pipeline, "" when it has none.
func (d *RunDefaults) DefaultPipeline(ctx context.Context, projectID bson.ObjectID) (string, error) {
	row, err := d.store.ForProject(ctx, projectID)
	if errors.Is(err, storage.ErrNoRunDefault) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return row.Pipeline, nil
}
