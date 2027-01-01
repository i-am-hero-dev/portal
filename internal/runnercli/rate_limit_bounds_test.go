package runnercli

import (
	"context"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/utc"
)

func TestRetryDelivery_ARefusalDoesNotRestartTheTries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gateway, sent := &HubError{Status: http.StatusBadGateway}, 0
		err := retryDelivery(t.Context(), func() error {
			if sent++; sent == 4 {
				return tooMany("10")
			}
			return gateway
		})
		require.ErrorIs(t, err, gateway)
		require.Equal(t, 5, sent, "four ordinary tries and the refused one")
	})
}

func TestRetryDelivery_WithoutAHeartbeatTheWaitHasAnEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		began, sent := utc.Now(), 0
		err := retryDelivery(t.Context(), func() error { sent++; return tooMany("60") })
		_, limited := rateLimited(err)
		require.True(t, limited, "%v", err)
		require.Equal(t, 6, sent)
		require.Equal(t, 5*time.Minute, utc.Now().Sub(began))

		watched, cancel := context.WithTimeout(beaten(t.Context()), time.Hour-time.Second)
		defer cancel()
		sent = 0
		require.ErrorIs(t, retryDelivery(watched, func() error { sent++; return tooMany("60") }), context.DeadlineExceeded)
		require.Equal(t, 60, sent, "with a heartbeat, as long as the lease lasts")
	})
}
