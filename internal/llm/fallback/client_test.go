package fallback

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/llm/model"
)

// stubClient is a simple test implementation of the completer interface.
type stubClient struct {
	response     *model.CompletionResponse
	err          error
	streamResult *model.StreamResult
	streamChunks []string
	streamErr    error
	// streamErrAfterChunks simulates a provider that delivers some chunks
	// then fails mid-stream (e.g. connection drop).
	streamErrAfterChunks error
	closed               bool
}

func (s *stubClient) Complete(_ context.Context, _ *model.CompletionRequest) (*model.CompletionResponse, error) {
	return s.response, s.err
}

// StreamComplete delivers pre-configured chunks via callback, then returns result or error.
// If streamErr is set, it returns immediately (pre-stream failure).
// If streamErrAfterChunks is set, chunks are delivered first then the error is returned.
func (s *stubClient) StreamComplete(_ context.Context, _ *model.CompletionRequest, cb model.StreamCallback) (*model.StreamResult, error) {
	if s.streamErr != nil {
		return nil, s.streamErr
	}
	for _, chunk := range s.streamChunks {
		if err := cb(chunk); err != nil {
			return nil, err
		}
	}
	if s.streamErrAfterChunks != nil {
		return nil, s.streamErrAfterChunks
	}
	return s.streamResult, nil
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

// --- StreamComplete tests ---

func TestStreamComplete_PrimarySuccess(t *testing.T) {
	primary := &stubClient{
		streamChunks: []string{"Hello", " world"},
		streamResult: &model.StreamResult{
			Usage:    model.Usage{InputTokens: 10, OutputTokens: 5},
			Model:    "claude-sonnet-4-20250514",
			Provider: model.ProviderAnthropic,
		},
	}
	secondary := &stubClient{}

	fb := New(primary, secondary, zap.NewNop())
	var collected strings.Builder
	result, err := fb.StreamComplete(context.Background(), &model.CompletionRequest{}, func(chunk string) error {
		collected.WriteString(chunk)
		return nil
	})

	require.NoError(t, err)
	require.Equal(t, "Hello world", collected.String())
	require.Equal(t, int64(10), result.Usage.InputTokens)
	require.Equal(t, int64(5), result.Usage.OutputTokens)
	require.Equal(t, model.ProviderAnthropic, result.Provider)
}

func TestStreamComplete_PreStreamFailover(t *testing.T) {
	primary := &stubClient{streamErr: errors.New("primary unavailable")}
	secondary := &stubClient{
		streamChunks: []string{"fallback", " response"},
		streamResult: &model.StreamResult{
			Usage:    model.Usage{InputTokens: 8, OutputTokens: 3},
			Provider: model.ProviderOpenAI,
		},
	}

	fb := New(primary, secondary, zap.NewNop())
	var collected strings.Builder
	result, err := fb.StreamComplete(context.Background(), &model.CompletionRequest{}, func(chunk string) error {
		collected.WriteString(chunk)
		return nil
	})

	require.NoError(t, err)
	require.Equal(t, "fallback response", collected.String())
	require.Equal(t, model.ProviderOpenAI, result.Provider)
}

func TestStreamComplete_BothFail(t *testing.T) {
	primary := &stubClient{streamErr: errors.New("primary down")}
	secondary := &stubClient{streamErr: errors.New("secondary down")}

	fb := New(primary, secondary, zap.NewNop())
	_, err := fb.StreamComplete(context.Background(), &model.CompletionRequest{}, func(_ string) error {
		return nil
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "primary down")
	require.Contains(t, err.Error(), "secondary down")
}

func TestStreamComplete_MidStreamProviderError_NoFailover(t *testing.T) {
	// Simulate a provider that delivers chunks then fails (e.g. connection drop).
	// The fallback must NOT retry with secondary because chunks were already sent.
	primary := &stubClient{
		streamChunks:         []string{"partial"},
		streamErrAfterChunks: errors.New("connection lost"),
	}
	secondary := &stubClient{
		streamChunks: []string{"should not appear"},
		streamResult: &model.StreamResult{Provider: model.ProviderOpenAI},
	}

	fb := New(primary, secondary, zap.NewNop())
	var collected strings.Builder
	_, err := fb.StreamComplete(context.Background(), &model.CompletionRequest{}, func(chunk string) error {
		collected.WriteString(chunk)
		return nil
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "connection lost")
	// Secondary must not have been called — only "partial" should appear.
	require.Equal(t, "partial", collected.String())
}

func TestStreamComplete_MidStreamCallbackError_NoFailover(t *testing.T) {
	// Simulate callback error (e.g. HTTP write failure) during streaming.
	primary := &stubClient{
		streamChunks: []string{"partial"},
		streamResult: &model.StreamResult{Provider: model.ProviderAnthropic},
	}
	secondary := &stubClient{
		streamChunks: []string{"should not appear"},
		streamResult: &model.StreamResult{Provider: model.ProviderOpenAI},
	}

	cbErr := errors.New("write failed")
	fb := New(primary, secondary, zap.NewNop())
	_, err := fb.StreamComplete(context.Background(), &model.CompletionRequest{}, func(_ string) error {
		return cbErr
	})

	require.Error(t, err)
	require.ErrorIs(t, err, cbErr)
}

func TestStreamComplete_ContextCancellation(t *testing.T) {
	// This tests the fallback layer's behavior when both providers report context
	// cancellation. True cancellation propagation is handled by the SDK's HTTP client
	// respecting ctx.Done() — that behavior is tested at the integration level.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	primary := &stubClient{streamErr: context.Canceled}
	secondary := &stubClient{streamErr: context.Canceled}

	fb := New(primary, secondary, zap.NewNop())
	_, err := fb.StreamComplete(ctx, &model.CompletionRequest{}, func(_ string) error {
		return nil
	})

	require.Error(t, err)
	require.ErrorIs(t, err, context.Canceled)
}
