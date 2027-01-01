// Package service provides agent action business logic.
package service

import (
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/event"
)

// Config holds service dependencies for agent action operations.
type Config struct {
	Storage   agent.Storage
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
		return fmt.Errorf("agent action service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// New creates a new AgentActionService with validated dependencies.
func New(cfg Config) (*AgentActionService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &AgentActionService{
		storage:   cfg.Storage,
		publisher: cfg.Publisher,
		log:       cfg.Logger,
	}, nil
}
