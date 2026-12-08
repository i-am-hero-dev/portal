package service

import (
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	"iamhero.dev/internal/thought"
)

// Config holds service dependencies for thought operations.
type Config struct {
	Storage   thought.Storage
	Publisher event.Publisher
	Logger    *zap.Logger
}

// Validate checks that all required dependencies are set.
func (c Config) Validate() error {
	var errs []string
	if c.Storage == nil {
		errs = append(errs, "Storage is required")
	}
	if c.Publisher == nil {
		errs = append(errs, "Publisher is required")
	}
	if c.Logger == nil {
		errs = append(errs, "Logger is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("thought service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// New creates a new ThoughtService with validated dependencies.
func New(cfg Config) (*ThoughtService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &ThoughtService{
		storage:   cfg.Storage,
		publisher: cfg.Publisher,
		log:       cfg.Logger,
	}, nil
}
