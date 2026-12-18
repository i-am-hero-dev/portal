package dispatch

import (
	"context"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// apiClient adapts the SDK's message service (its New takes variadic
// request options) to Messages.
type apiClient struct{ c anthropicsdk.Client }

// NewAPIClient creates the Messages API client for the key.
func NewAPIClient(apiKey string) Messages {
	return &apiClient{c: anthropicsdk.NewClient(option.WithAPIKey(apiKey))}
}

// New sends one Messages API request (the SDK retries 429/5xx itself).
func (a *apiClient) New(ctx context.Context, p *anthropicsdk.MessageNewParams) (*anthropicsdk.Message, error) {
	return a.c.Messages.New(ctx, *p)
}
