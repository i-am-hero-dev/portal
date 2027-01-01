package runnercli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

func TestReadoptLeaseEpoch(t *testing.T) {
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "7", r.Header.Get(proto.LeaseHeader))
		w.Header().Set(proto.LeaseHeader, "stale")
		w.WriteHeader(http.StatusConflict)
	}))
	defer hub.Close()
	client := NewClient(hub.URL, "paired")
	ctx := context.Background()
	_, err := client.Readopt(ctx, "run", 7)
	require.ErrorIs(t, err, ErrStaleEpoch)
	require.NotErrorIs(t, err, ErrRunGone)
	require.ErrorIs(t, client.SendLog(proto.WithLeaseEpoch(ctx, 7), "run", "late", false), ErrStaleEpoch)
}
