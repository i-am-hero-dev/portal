package runnercli

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runnercli/mocks"
)

// A chunk that the hub refused for the rate limit is sent again with what came since.
func TestLogShipper_ARefusedChunkStaysPending(t *testing.T) {
	send := mocks.NewLogSender(t)
	var got []string
	refuse := true
	send.EXPECT().SendLog(mock.Anything, "run1", mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _, text string, _ bool) error {
		if refuse {
			return &HubError{Status: http.StatusTooManyRequests, RetryAfter: "29"}
		}
		got = append(got, text)
		return nil
	})
	s := &LogShipper{Send: send, RunID: "run1", Mask: NewMasker(), Log: zap.NewNop()}
	s.Write("first\n")
	s.Snapshot("screen")
	require.Error(t, s.flush(t.Context(), false))
	s.Write("second\n")
	assert.Empty(t, got)

	refuse = false
	require.NoError(t, s.flush(t.Context(), false))
	assert.Equal(t, []string{"first\nsecond\n", "screen"}, got)
}

// The masker keeps state: a refused text is not read by it again, or the lines before an
// open private key would be taken for a part of it.
func TestLogShipper_ARefusedChunkIsMaskedOnce(t *testing.T) {
	send := mocks.NewLogSender(t)
	var got string
	refuse := true
	send.EXPECT().SendLog(mock.Anything, "run1", mock.Anything, false).RunAndReturn(func(_ context.Context, _, text string, _ bool) error {
		if refuse {
			return &HubError{Status: http.StatusTooManyRequests, RetryAfter: "29"}
		}
		got += text
		return nil
	})
	s := &LogShipper{Send: send, RunID: "run1", Mask: NewMasker(), Log: zap.NewNop()}
	s.Write("before\n-----BEGIN PRIVATE KEY-----\nabc\n")
	require.Error(t, s.flush(t.Context(), false))
	refuse = false
	require.NoError(t, s.flush(t.Context(), false))
	assert.True(t, strings.HasPrefix(got, "before\n"), "%q", got)
}
