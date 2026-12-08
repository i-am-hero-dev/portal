package runnercli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

// The mirror token comes from pull-token; a hub without that route (older)
// answers Fiber's "Cannot POST" 404 and the push token is used (HERO-213).
func TestClient_PullTokenFallsBackOnAnOlderHub(t *testing.T) {
	for name, tc := range map[string]struct {
		pullExists bool
		want       string
	}{
		"new hub": {true, "read-tok"},
		"old hub": {false, "push-tok"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/runner/v1/runs/r1/pull-token" && tc.pullExists:
					_, _ = w.Write([]byte(`{"token":"read-tok"}`))
				case r.URL.Path == "/api/runner/v1/runs/r1/push-token":
					_, _ = w.Write([]byte(`{"token":"push-tok"}`))
				default:
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte("Cannot POST /api/runner/v1/runs/r1/pull-token"))
				}
			}))
			t.Cleanup(srv.Close)
			c := NewClient(srv.URL, "t")
			tok, err := c.PullToken(context.Background(), "r1", "tggo/iamhero.dev")
			require.NoError(t, err)
			require.Equal(t, tc.want, tok)
		})
	}
}
