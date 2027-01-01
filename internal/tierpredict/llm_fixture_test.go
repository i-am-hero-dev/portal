package tierpredict_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"

	llmmocks "iamhero.dev/internal/llm/mocks"
	llmmodel "iamhero.dev/internal/llm/model"
)

// script answers with the next scripted reply and keeps what it was asked.
type script struct {
	mock    *llmmocks.Client
	replies []string
	asked   []*llmmodel.CompletionRequest
	// down fails every call while set.
	down error
}

func newScript(t *testing.T, replies ...string) *script {
	t.Helper()
	s := &script{mock: llmmocks.NewClient(t), replies: replies}
	s.mock.EXPECT().Complete(mock.Anything, mock.Anything).RunAndReturn(s.complete).Maybe()
	return s
}

func (s *script) complete(_ context.Context, r *llmmodel.CompletionRequest) (*llmmodel.CompletionResponse, error) {
	s.asked = append(s.asked, r)
	if s.down != nil {
		return nil, s.down
	}
	i := len(s.asked) - 1
	if i >= len(s.replies) {
		i = len(s.replies) - 1
	}
	return &llmmodel.CompletionResponse{Content: s.replies[i], Model: "test-model", Usage: llmmodel.Usage{InputTokens: 10, OutputTokens: 5}}, nil
}
