package mcpserver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestSameModel(t *testing.T) {
	for _, names := range [][2]string{
		{"Claude Opus 5.6", "Opus 5.6"},
		{"Claude Opus 5.6", "claude-opus-5-6"},
		{"claude-opus-5-6", "us.anthropic.claude-opus-5-6-v1:0"},
		{"claude-opus-4-20250514", "Opus 4"},
		{"claude-3-5-sonnet", "Sonnet 3.5"},
		{"Claude", "claude opus"},
		{"Anthropic Claude", "Sonnet"},
		{"Opus 5", "Opus 5.6"},
		{"GPT Codex", "Codex"},
		{"Codex (GPT-6)", "gpt-6-codex"},
		{"OpenAI Codex", "GPT-6"},
		{"o4-mini", "Codex"},
		{"Gemini 3 Pro", "google/gemini-3-pro"},
	} {
		assert.True(t, sameModel(names[0], names[1]), "%v", names)
		assert.True(t, sameModel(names[1], names[0]), "%v", names)
	}
	for _, names := range [][2]string{
		{"Claude Opus 5.6", "GPT Codex"},
		{"claude-opus-5-6", "Codex (GPT-6)"},
		{"Claude Opus 5.6", "Claude Sonnet 5.6"},
		{"Opus 5.5", "claude-opus-5-6"},
		{"Claude", "Gemini 3 Pro"},
		{"Gemini 3 Pro", "Grok 4"},
	} {
		assert.False(t, sameModel(names[0], names[1]), "%v", names)
		assert.False(t, sameModel(names[1], names[0]), "%v", names)
	}
}

func TestLater(t *testing.T) {
	first := &taskmodel.Comment{CreatedAt: utc.Now()}
	second := &taskmodel.Comment{CreatedAt: first.CreatedAt.Add(time.Second)}
	assert.Same(t, second, later(first, second))
	assert.Same(t, second, later(second, first))
}
