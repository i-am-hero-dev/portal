package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Questions are sorted only with the switch and an Anthropic key; otherwise
// they reach the owner at once.
func TestQuestionTriageOn(t *testing.T) {
	assert.True(t, (&LLMConfig{QuestionTriage: true, AnthropicKey: "a"}).QuestionTriageOn())
	assert.False(t, (&LLMConfig{QuestionTriage: true, OpenAIKey: "o"}).QuestionTriageOn(), "the limit is counted in Claude's prices")
	assert.False(t, (&LLMConfig{QuestionTriage: true}).QuestionTriageOn())
	assert.False(t, (&LLMConfig{AnthropicKey: "a"}).QuestionTriageOn())
}
