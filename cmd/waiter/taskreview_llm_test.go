package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/llm"
	anthropicclient "iamhero.dev/internal/llm/anthropic"
)

// With both keys set the shared client falls back to OpenAI when Anthropic
// fails; the review's client must not: it is Anthropic only, so an Anthropic
// outage reaches the review as an error and the review fails open.
func TestBuildTaskReviewLLM_NeverFallsBackToOpenAI(t *testing.T) {
	both := config.LLMConfig{Provider: "anthropic", AnthropicKey: "a", OpenAIKey: "o"}
	got := buildTaskReviewLLM(both, zap.NewNop())
	_, isAnthropic := unwrapLogged(got).(*anthropicclient.Client)
	assert.True(t, isAnthropic, "the review gets the Anthropic client only, got %T", got)

	// The shared client, for contrast, is the fallback chain.
	_, sharedIsAnthropic := unwrapLogged(buildWaiterLLMClient(both, zap.NewNop())).(*anthropicclient.Client)
	assert.False(t, sharedIsAnthropic, "the shared client keeps its OpenAI fallback")

	openAIFirst := config.LLMConfig{Provider: "openai", AnthropicKey: "a", OpenAIKey: "o"}
	_, isAnthropic = unwrapLogged(buildTaskReviewLLM(openAIFirst, zap.NewNop())).(*anthropicclient.Client)
	assert.True(t, isAnthropic, "LLM_PROVIDER=openai does not move the review to OpenAI")
}

func TestBuildTaskReviewLLM_NoAnthropicKeyMeansNoReview(t *testing.T) {
	assert.Nil(t, buildTaskReviewLLM(config.LLMConfig{OpenAIKey: "o"}, zap.NewNop()), "an OpenAI key alone does not run the review")
	assert.Nil(t, buildTaskReviewLLM(config.LLMConfig{}, zap.NewNop()))
}

// unwrapLogged strips the outbound-call logging wrapper so the tests see the
// provider client underneath.
func unwrapLogged(c llm.Client) llm.Client {
	if l, ok := c.(*llm.Logged); ok {
		return l.Inner()
	}
	return c
}
