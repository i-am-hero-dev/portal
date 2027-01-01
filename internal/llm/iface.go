// Package llm provides a unified interface for LLM provider clients.
// It abstracts over multiple providers (Anthropic, OpenAI) allowing
// background jobs to use either one, or one as the fallback of the other.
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
	// Close releases any resources held by the client.
	Close() error
}
