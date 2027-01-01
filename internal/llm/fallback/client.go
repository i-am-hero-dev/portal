// Package fallback provides a failover LLM client that tries a secondary
// provider when the primary fails. This supports NFR22 (transparent failover).
package fallback

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/llm/model"
	"iamhero.dev/pkg/logctx"
)

// completer mirrors llm.Client to avoid an import cycle.
// Any type satisfying llm.Client also satisfies this interface.
type completer interface {
	Complete(ctx context.Context, req *model.CompletionRequest) (*model.CompletionResponse, error)
	Close() error
}

// Compile-time check: *Client must satisfy the local completer interface,
// which mirrors llm.Client (avoiding an import cycle).
var _ completer = (*Client)(nil)

// Client wraps primary and secondary LLM clients with automatic failover.
// When the primary provider fails, it logs a warning and retries with
// the secondary. Returns a combined error only if both fail.
type Client struct {
	primary   completer
	secondary completer
	log       *zap.Logger
}

// New creates a fallback client with primary and secondary providers.
func New(primary, secondary completer, log *zap.Logger) *Client {
	return &Client{primary: primary, secondary: secondary, log: log}
}

// Complete tries the primary provider first; on failure, falls back to secondary.
func (c *Client) Complete(ctx context.Context, req *model.CompletionRequest) (*model.CompletionResponse, error) {
	resp, err := c.primary.Complete(ctx, req)
	if err == nil {
		return resp, nil
	}

	logctx.L(ctx, c.log).Warn("primary LLM failed, trying secondary", zap.Error(err))

	resp, secondaryErr := c.secondary.Complete(ctx, req)
	if secondaryErr != nil {
		return nil, fmt.Errorf("all providers failed: %w", errors.Join(err, secondaryErr))
	}

	return resp, nil
}

// Close releases resources for both primary and secondary clients.
// Always attempts to close both, combining any errors.
func (c *Client) Close() error {
	return errors.Join(c.primary.Close(), c.secondary.Close())
}
