package runnercli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
)

func TestClient_GitOperationPollsWithSameIdentityAndInput(t *testing.T) {
	t.Parallel()
	var id atomic.Value
	var requests atomic.Int32
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer runner", r.Header.Get("Authorization"))
		assert.Equal(t, "/api/runner/v1/runs/run/pull-token", r.URL.Path)
		var input proto.RepoRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&input))
		assert.Equal(t, "owner/repo", input.Repo)
		header := r.Header.Get(proto.GitOperationHeader)
		assert.NotEmpty(t, header)
		switch requests.Add(1) {
		case 1:
			id.Store(header)
			assert.Empty(t, r.Header.Get(proto.GitPendingHeader))
			w.WriteHeader(http.StatusServiceUnavailable)
		case 2:
			assert.Equal(t, id.Load(), header)
			assert.Empty(t, r.Header.Get(proto.GitPendingHeader))
			w.Header().Set(proto.GitPendingHeader, "1")
			w.WriteHeader(http.StatusAccepted)
		case 3:
			assert.Equal(t, id.Load(), header)
			assert.Equal(t, "1", r.Header.Get(proto.GitPendingHeader))
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			assert.Equal(t, id.Load(), header)
			assert.Equal(t, "1", r.Header.Get(proto.GitPendingHeader))
			assert.NoError(t, json.NewEncoder(w).Encode(proto.PushToken{Token: "cached-token"}))
		}
	}))
	t.Cleanup(hub.Close)

	token, err := NewClient(hub.URL, "runner").PullToken(context.Background(), "run", "owner/repo")
	require.NoError(t, err)
	require.Equal(t, "cached-token", token)
	require.EqualValues(t, 4, requests.Load())
}
