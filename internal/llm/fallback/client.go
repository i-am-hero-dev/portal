// Package fallback provides a failover LLM client that tries a secondary
// provider when the primary fails. This supports NFR22 (transparent failover).
package fallback

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/llm/model"
)

// completer mirrors llm.Client to avoid an import cycle.
// Any type satisfying llm.Client also satisfies this interface.
type completer interface {
	Complete(ctx context.Context, req *model.CompletionRequest) (*model.CompletionResponse, error)
	StreamComplete(ctx context.Context, req *model.CompletionRequest, cb model.StreamCallback) (*model.StreamResult, error)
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

	c.log.Warn("primary LLM failed, trying secondary", zap.Error(err))

	resp, secondaryErr := c.secondary.Complete(ctx, req)
	if secondaryErr != nil {
		return nil, fmt.Errorf("all providers failed: %w", errors.Join(err, secondaryErr))
	}

	return resp, nil
}

// StreamComplete tries the primary provider for streaming; on pre-stream failure,
// falls back to secondary with a warning. Mid-stream errors (after any chunk was
// delivered) propagate directly — no failover to avoid partial/duplicate content.
func (c *Client) StreamComplete(ctx context.Context, req *model.CompletionRequest, cb model.StreamCallback) (*model.StreamResult, error) {
	// Track whether any chunks were delivered to detect mid-stream errors.
	chunksDelivered := false
	wrappedCb := func(chunk string) error {
		chunksDelivered = true
		return cb(chunk)
	}

	result, err := c.primary.StreamComplete(ctx, req, wrappedCb)
	if err == nil {
		return result, nil
	}

	// Mid-stream error: chunks were already sent to the caller, failover
	// would produce duplicate/partial content.
	if chunksDelivered {
		return nil, err
	}

	c.log.Warn("primary LLM streaming failed, trying secondary", zap.Error(err))

	result, secondaryErr := c.secondary.StreamComplete(ctx, req, cb)
	if secondaryErr != nil {
		return nil, fmt.Errorf("all providers streaming failed: %w", errors.Join(err, secondaryErr))
	}

	return result, nil
}

// Close releases resources for both primary and secondary clients.
// Always attempts to close both, combining any errors.
func (c *Client) Close() error {
	return errors.Join(c.primary.Close(), c.secondary.Close())
}
