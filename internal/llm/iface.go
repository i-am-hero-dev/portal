// Package llm provides a unified interface for LLM provider clients.
// It abstracts over multiple providers (Anthropic, OpenAI) allowing
// the chat service to swap or failover between them transparently.
package llm

import (
	"context"

	"iamhero.dev/internal/llm/model"
)

// Client defines the interface for LLM provider communication.
// Implementations wrap provider-specific SDKs and normalize
// request/response formats into our domain types.
type Client interface {
	// Complete sends a completion request to the LLM and returns the response.
	Complete(ctx context.Context, req *model.CompletionRequest) (*model.CompletionResponse, error)
	// StreamComplete sends a completion request and streams the response token-by-token
	// via the callback. Content is delivered incrementally; the returned StreamResult
	// contains only usage metadata. Returns immediately on context cancellation.
	StreamComplete(ctx context.Context, req *model.CompletionRequest, cb model.StreamCallback) (*model.StreamResult, error)
	// Close releases any resources held by the client.
	Close() error
}
