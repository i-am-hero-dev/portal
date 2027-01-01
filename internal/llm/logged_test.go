package llm

import (
	"context"
	"errors"
	"fmt"
	"testing"

	anthropicsdk "github.com/anthropics/anthropic-sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/llm/model"
	"iamhero.dev/pkg/logctx"
)

type fakeClient struct{ err error }

func (f fakeClient) Complete(context.Context, *model.CompletionRequest) (*model.CompletionResponse, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &model.CompletionResponse{Content: "answer", Model: "m-1", Usage: model.Usage{InputTokens: 7, OutputTokens: 3}}, nil
}

func (fakeClient) Close() error { return nil }

func TestLogged_LogsSizesNotContent(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	l := NewLogged(fakeClient{}, "anthropic", zap.New(core))
	ctx := logctx.New(context.Background())
	req := &model.CompletionRequest{SystemPrompt: "sys", Messages: []model.Message{{Role: model.RoleUser, Content: "hello alice"}}, MaxTokens: 50}

	_, err := l.Complete(ctx, req)
	require.NoError(t, err)

	require.Equal(t, 1, logs.Len())
	m := logs.All()[0].ContextMap()
	assert.Equal(t, "anthropic", m["target"])
	assert.EqualValues(t, 14, m["prompt_chars"])
	assert.EqualValues(t, 7, m["tokens_in"])
	assert.EqualValues(t, 3, m["tokens_out"])
	assert.Equal(t, logctx.TraceID(ctx), m["trace_id"])
	assert.NotContains(t, m, "answer")
}

func TestLogged_FailureIsWarned(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	l := NewLogged(fakeClient{err: errors.New("rate limited")}, "openai", zap.New(core))
	_, err := l.Complete(context.Background(), &model.CompletionRequest{})
	require.Error(t, err)
	assert.Equal(t, zap.WarnLevel, logs.All()[0].Level)
}

// A provider error echoes the request (URL, raw response) and so the prompt:
// the line carries the status and kind, never the text.
func TestLogged_ErrorTextNeverLogged(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	apiErr := &anthropicsdk.Error{StatusCode: 429}
	wrapped := fmt.Errorf("anthropic completion: %w: prompt was: fix the DEMO-1 login for alice", apiErr)
	l := NewLogged(fakeClient{err: wrapped}, "anthropic", zap.New(core))
	_, err := l.Complete(context.Background(), &model.CompletionRequest{})
	require.Error(t, err)

	m := logs.All()[0].ContextMap()
	assert.EqualValues(t, 429, m["status"])
	assert.NotEmpty(t, m["error_kind"])
	for k, v := range m {
		assert.NotContains(t, fmt.Sprint(v), "alice", k)
	}
}
