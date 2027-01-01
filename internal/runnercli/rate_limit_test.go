package runnercli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func tooMany(after string) error {
	return &HubError{Path: "/x", Status: http.StatusTooManyRequests, RetryAfter: after}
}

func TestHubError_RetryAfter(t *testing.T) {
	t.Parallel()
	for after, want := range map[string]time.Duration{
		"1": time.Second, "60": time.Minute, "300": 5 * time.Minute, "301": 5 * time.Minute,
		"": 5 * time.Second, "0": 5 * time.Second, "-3": 5 * time.Second, "soon": 5 * time.Second,
		"99999999999999999999": 5 * time.Second,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if after != "" {
				w.Header().Set("Retry-After", after)
			}
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		wait, limited := rateLimited(NewClient(srv.URL, "paired").post(t.Context(), "/x", struct{}{}, nil))
		srv.Close()
		require.True(t, limited, after)
		require.Equal(t, want, wait, after)
	}
	_, limited := rateLimited(&HubError{Status: http.StatusServiceUnavailable, RetryAfter: "3"})
	require.False(t, limited)
	_, limited = rateLimited(nil)
	require.False(t, limited)
}

func TestRetryDelivery_ARefusalWithATimeIsNoTry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began, sent := utc.Now(), []time.Duration{}
		err := retryDelivery(t.Context(), func() error {
			sent = append(sent, utc.Now().Sub(began))
			switch n := len(sent); {
			case n <= 6:
				return tooMany("10")
			case n <= 9:
				return &HubError{Status: http.StatusBadGateway}
			}
			return nil
		})
		require.NoError(t, err)
		s := time.Second
		require.Equal(t, []time.Duration{0, 10 * s, 20 * s, 30 * s, 40 * s, 50 * s, 60 * s, 61 * s, 63 * s, 67 * s}, sent)
	})
}

func TestRetryDelivery_TheLeaseEndsDuringTheWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		began, sent := utc.Now(), 0
		require.ErrorIs(t, retryDelivery(ctx, func() error { sent++; return tooMany("60") }), context.DeadlineExceeded)
		require.Equal(t, 1, sent)
		require.Equal(t, 3*time.Second, utc.Now().Sub(began))

		sent = 0
		require.ErrorIs(t, retryDelivery(t.Context(), func() error {
			if sent++; sent == 1 {
				return tooMany("60")
			}
			return ErrStaleEpoch
		}), ErrStaleEpoch)
		require.Equal(t, 2, sent)
	})
}
