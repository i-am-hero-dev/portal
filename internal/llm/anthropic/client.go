// Package anthropic wraps the Anthropic SDK to implement the llm.Client interface.
// It uses Claude Sonnet 4 as the default model for chat completions.
package anthropic

import (
	"context"
	"fmt"
	"strings"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm"
	"iamhero.dev/internal/llm/model"
)

// Compile-time check: *Client must satisfy llm.Client.
var _ llm.Client = (*Client)(nil)

// defaultModel is the Claude model used for chat completions. The previous
// claude-sonnet-4-20250514 is retired and returns 404.
const defaultModel anthropicsdk.Model = "claude-opus-5-5"

// Client wraps the Anthropic SDK for LLM completions.
type Client struct {
	client anthropicsdk.Client
	log    *zap.Logger
}

// New creates an Anthropic client with the given API key.
func New(apiKey string, log *zap.Logger) *Client {
	c := anthropicsdk.NewClient(option.WithAPIKey(apiKey))
	return &Client{client: c, log: log}
}

// NewSingleTry creates a client that sends each request once. The SDK's own
// retries (two by default) are invisible to the caller, and a request whose
// answer was lost may still be billed; a caller that counts money per call
// repeats the call itself.
func NewSingleTry(apiKey string, log *zap.Logger) *Client {
	c := anthropicsdk.NewClient(option.WithAPIKey(apiKey), option.WithMaxRetries(0))
	return &Client{client: c, log: log}
}

// buildMessages converts domain messages into Anthropic SDK message params.
func buildMessages(msgs []model.Message) []anthropicsdk.MessageParam {
	out := make([]anthropicsdk.MessageParam, 0, len(msgs))
	for _, m := range msgs {
		switch m.Role {
		case model.RoleUser:
			out = append(out, anthropicsdk.NewUserMessage(anthropicsdk.NewTextBlock(m.Content)))
		case model.RoleAssistant:
			out = append(out, anthropicsdk.NewAssistantMessage(anthropicsdk.NewTextBlock(m.Content)))
		}
	}
	return out
}

// buildParams creates MessageNewParams from a domain request.
func buildParams(req *model.CompletionRequest) anthropicsdk.MessageNewParams {
	params := anthropicsdk.MessageNewParams{
		Model:     defaultModel,
		MaxTokens: int64(req.MaxTokens),
		Messages:  buildMessages(req.Messages),
		// Temperature is intentionally not sent: current models reject
		// sampling parameters with a 400. req.Temperature is ignored here.
	}
	if req.SystemPrompt != "" {
		params.System = []anthropicsdk.TextBlockParam{{Text: req.SystemPrompt}}
	}
	if req.AnthropicModel != "" {
		params.Model = req.AnthropicModel
	}
	return params
}

// Complete sends a completion request to the Anthropic Messages API.
func (c *Client) Complete(ctx context.Context, req *model.CompletionRequest) (*model.CompletionResponse, error) {
	resp, err := c.client.Messages.New(ctx, buildParams(req))
	if err != nil {
		return nil, fmt.Errorf("anthropic completion: %w", err)
	}

	content := extractTextContent(resp)

	return &model.CompletionResponse{
		Content:  content,
		Model:    resp.Model,
		Provider: model.ProviderAnthropic,
		Usage: model.Usage{
			InputTokens:  resp.Usage.InputTokens,
			OutputTokens: resp.Usage.OutputTokens,
		},
	}, nil
}

// Close is a no-op for the Anthropic client (HTTP client does not need cleanup).
func (c *Client) Close() error {
	return nil
}

// extractTextContent concatenates all text blocks from the response.
func extractTextContent(resp *anthropicsdk.Message) string {
	var b strings.Builder
	for i := range resp.Content {
		if resp.Content[i].Type == "text" {
			b.WriteString(resp.Content[i].Text)
		}
	}
	return b.String()
}
