// Package openai wraps the OpenAI SDK to implement the llm.Client interface.
// It uses GPT-4o as the default model for chat completions.
package openai

import (
	"context"
	"fmt"

	openaisdk "github.com/openai/openai-go/v2"
	"github.com/openai/openai-go/v2/option"
	"github.com/openai/openai-go/v2/packages/param"
	"github.com/openai/openai-go/v2/shared"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm"
	"iamhero.dev/internal/llm/model"
)

// Compile-time check: *Client must satisfy llm.Client.
var _ llm.Client = (*Client)(nil)

// defaultModel is the OpenAI model used for chat completions.
const defaultModel = shared.ChatModelGPT4o

// Client wraps the OpenAI SDK for LLM completions.
type Client struct {
	client openaisdk.Client
	log    *zap.Logger
}

// New creates an OpenAI client with the given API key.
func New(apiKey string, log *zap.Logger) *Client {
	c := openaisdk.NewClient(option.WithAPIKey(apiKey))
	return &Client{client: c, log: log}
}

// buildMessages converts domain messages into OpenAI SDK message params,
// prepending the system prompt as a system message when present.
func buildMessages(req *model.CompletionRequest) []openaisdk.ChatCompletionMessageParamUnion {
	msgs := make([]openaisdk.ChatCompletionMessageParamUnion, 0, len(req.Messages)+1)
	if req.SystemPrompt != "" {
		msgs = append(msgs, openaisdk.SystemMessage(req.SystemPrompt))
	}
	for _, m := range req.Messages {
		switch m.Role {
		case model.RoleUser:
			msgs = append(msgs, openaisdk.UserMessage(m.Content))
		case model.RoleAssistant:
			msgs = append(msgs, openaisdk.AssistantMessage(m.Content))
		}
	}
	return msgs
}

// Complete sends a completion request to the OpenAI Chat Completions API.
func (c *Client) Complete(ctx context.Context, req *model.CompletionRequest) (*model.CompletionResponse, error) {
	params := openaisdk.ChatCompletionNewParams{
		Model:               defaultModel,
		Messages:            buildMessages(req),
		MaxCompletionTokens: param.NewOpt(int64(req.MaxTokens)),
		Temperature:         param.NewOpt(req.Temperature),
	}

	resp, err := c.client.Chat.Completions.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("openai completion: %w", err)
	}

	content := ""
	if len(resp.Choices) > 0 {
		content = resp.Choices[0].Message.Content
	}

	return &model.CompletionResponse{
		Content:  content,
		Model:    resp.Model,
		Provider: model.ProviderOpenAI,
		Usage: model.Usage{
			InputTokens:  resp.Usage.PromptTokens,
			OutputTokens: resp.Usage.CompletionTokens,
		},
	}, nil
}

// StreamComplete sends a streaming completion request to the OpenAI Chat Completions API.
// Text chunks are delivered incrementally via the callback. Usage data arrives in
// the final chunk when StreamOptions.IncludeUsage is enabled.
func (c *Client) StreamComplete(ctx context.Context, req *model.CompletionRequest, cb model.StreamCallback) (*model.StreamResult, error) {
	params := openaisdk.ChatCompletionNewParams{
		Model:               defaultModel,
		Messages:            buildMessages(req),
		MaxCompletionTokens: param.NewOpt(int64(req.MaxTokens)),
		Temperature:         param.NewOpt(req.Temperature),
		StreamOptions: openaisdk.ChatCompletionStreamOptionsParam{
			IncludeUsage: param.NewOpt(true),
		},
	}

	stream := c.client.Chat.Completions.NewStreaming(ctx, params)
	defer stream.Close()

	var result model.StreamResult
	result.Provider = model.ProviderOpenAI

	for stream.Next() {
		chunk := stream.Current()

		if len(chunk.Choices) > 0 {
			delta := chunk.Choices[0].Delta.Content
			if delta != "" {
				if err := cb(delta); err != nil {
					return nil, fmt.Errorf("openai streaming callback: %w", err)
				}
			}
		}

		// Usage arrives in the final chunk when IncludeUsage is true.
		// Check total tokens to handle edge cases where one count is zero.
		if chunk.Usage.PromptTokens+chunk.Usage.CompletionTokens > 0 {
			result.Usage.InputTokens = chunk.Usage.PromptTokens
			result.Usage.OutputTokens = chunk.Usage.CompletionTokens
			result.Model = chunk.Model
		}
	}

	if err := stream.Err(); err != nil {
		return nil, fmt.Errorf("openai streaming: %w", err)
	}

	return &result, nil
}

// Close is a no-op for the OpenAI client (HTTP client does not need cleanup).
func (c *Client) Close() error {
	return nil
}
