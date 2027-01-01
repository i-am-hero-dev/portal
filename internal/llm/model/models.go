// Package model defines request/response types for LLM interactions.
// These types normalize across multiple providers (Anthropic, OpenAI)
// into a single domain representation.
package model

// Provider identifies which LLM provider handled a request.
type Provider string

const (
	ProviderAnthropic Provider = "anthropic"
	ProviderOpenAI    Provider = "openai"
)

// Role represents the role of a message in a conversation.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

// Message represents a single message in a conversation history.
type Message struct {
	Role    Role
	Content string
}

// CompletionRequest holds parameters for an LLM completion call.
type CompletionRequest struct {
	// AnthropicModel picks a Claude model for this call ("" = the client's
	// default). Small structured jobs (inbox triage, HERO-315) use a cheap
	// model; the OpenAI fallback ignores it.
	AnthropicModel string
	SystemPrompt   string
	Messages       []Message
	MaxTokens      int
	Temperature    float64
}

// CompletionResponse holds the result of an LLM completion call.
type CompletionResponse struct {
	Content  string
	Usage    Usage
	Model    string
	Provider Provider
}

// Usage tracks token consumption for cost management.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
}
