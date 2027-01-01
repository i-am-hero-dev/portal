package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	llmmodel "iamhero.dev/internal/llm/model"
)

// One reservation of money covers one request, so the waiter's client must not
// repeat one: not after a lost answer, also on a connection used before, and
// not after an error the SDK would retry.
func TestBuildQuestionTriageLLM_OneRequestPerCall(t *testing.T) {
	var posts atomic.Int32
	var mode atomic.Value
	mode.Store("ok")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		posts.Add(1)
		switch mode.Load() {
		case "hang up":
			panic(http.ErrAbortHandler)
		case "overloaded":
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"type":"message","role":"assistant","model":"claude-haiku-5-5","content":[{"type":"text","text":"{}"}],"usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	c := buildQuestionTriageLLM(config.LLMConfig{AnthropicKey: "stand-in", OpenAIKey: "o"}, zap.NewNop())
	call := func() error {
		_, err := c.Complete(context.Background(), &llmmodel.CompletionRequest{MaxTokens: 1, Messages: []llmmodel.Message{{Role: llmmodel.RoleUser, Content: "x"}}})
		return err
	}
	require.NoError(t, call())
	for i, m := range []string{"hang up", "overloaded"} {
		mode.Store(m)
		require.Error(t, call(), m)
		assert.EqualValues(t, i+2, posts.Load(), m)
	}
}
