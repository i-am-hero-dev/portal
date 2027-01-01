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

// Close is a no-op for the OpenAI client (HTTP client does not need cleanup).
func (c *Client) Close() error {
	return nil
}
