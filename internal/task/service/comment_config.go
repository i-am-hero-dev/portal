package service

import (
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/task"
)

// CommentConfig holds dependencies for the comment service.
type CommentConfig struct {
	Storage     task.CommentStorage
	TaskStorage task.Storage
	Publisher   event.Publisher
	Logger      *zap.Logger
	// Watcher hears about new comments (agent inbox). Optional.
	Watcher task.Watcher
}

// Validate checks that all required dependencies are set.
func (c CommentConfig) Validate() error {
	var errs []string
	if c.Storage == nil {
		errs = append(errs, "Storage is required")
	}
	if c.TaskStorage == nil {
		errs = append(errs, "TaskStorage is required")
	}
	if c.Publisher == nil {
		errs = append(errs, "Publisher is required")
	}
	if c.Logger == nil {
		errs = append(errs, "Logger is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("comment service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// NewCommentService creates a new CommentService with validated dependencies.
func NewCommentService(cfg CommentConfig) (*CommentServiceImpl, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &CommentServiceImpl{
		storage:     cfg.Storage,
		taskStorage: cfg.TaskStorage,
		publisher:   cfg.Publisher,
		log:         cfg.Logger,
		watcher:     cfg.Watcher,
	}, nil
}
