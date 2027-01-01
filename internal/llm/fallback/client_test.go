package fallback

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm/model"
)

// stubClient is a simple test implementation of the completer interface.
type stubClient struct {
	response *model.CompletionResponse
	err      error
	closed   bool
}

func (s *stubClient) Complete(_ context.Context, _ *model.CompletionRequest) (*model.CompletionResponse, error) {
	return s.response, s.err
}

func (s *stubClient) Close() error {
	s.closed = true
	return nil
}

// --- Complete tests ---

func TestFallbackClient_PrimarySuccess(t *testing.T) {
	primary := &stubClient{response: &model.CompletionResponse{Content: "primary", Provider: model.ProviderAnthropic}}
	secondary := &stubClient{response: &model.CompletionResponse{Content: "secondary", Provider: model.ProviderOpenAI}}

	fb := New(primary, secondary, zap.NewNop())
	resp, err := fb.Complete(context.Background(), &model.CompletionRequest{Messages: []model.Message{{Content: "hi"}}})

	require.NoError(t, err)
	require.Equal(t, "primary", resp.Content)
}

func TestFallbackClient_PrimaryFails_SecondarySucceeds(t *testing.T) {
	primary := &stubClient{err: errors.New("api error")}
	secondary := &stubClient{response: &model.CompletionResponse{Content: "fallback", Provider: model.ProviderOpenAI}}

	fb := New(primary, secondary, zap.NewNop())
	resp, err := fb.Complete(context.Background(), &model.CompletionRequest{Messages: []model.Message{{Content: "hi"}}})

	require.NoError(t, err)
	require.Equal(t, "fallback", resp.Content)
}

func TestFallbackClient_BothFail(t *testing.T) {
	primary := &stubClient{err: errors.New("primary error")}
	secondary := &stubClient{err: errors.New("secondary error")}

	fb := New(primary, secondary, zap.NewNop())
	_, err := fb.Complete(context.Background(), &model.CompletionRequest{Messages: []model.Message{{Content: "hi"}}})

	require.Error(t, err)
	require.Contains(t, err.Error(), "primary error")
	require.Contains(t, err.Error(), "secondary error")
}

func TestFallbackClient_Close(t *testing.T) {
	primary := &stubClient{}
	secondary := &stubClient{}

	fb := New(primary, secondary, zap.NewNop())
	err := fb.Close()

	require.NoError(t, err)
	require.True(t, primary.closed)
	require.True(t, secondary.closed)
}
