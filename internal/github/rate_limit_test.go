package github

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRateLimited(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	in := func(d time.Duration) string { return strconv.FormatInt(now.Add(d).Unix(), 10) }
	for name, c := range map[string]struct {
		status int
		header map[string]string
		body   string
		want   time.Duration // 0 = not a rate limit
	}{
		"missing permission":        {403, map[string]string{"X-RateLimit-Remaining": "4999"}, `{"message":"Resource not accessible"}`, 0},
		"not found":                 {404, map[string]string{"X-RateLimit-Remaining": "0"}, "", 0},
		"hourly limit":              {403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": in(20 * time.Minute)}, "", 20 * time.Minute},
		"the reset is over already": {403, map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": in(-time.Minute)}, "", time.Second},
		"retry after":               {403, map[string]string{"Retry-After": "90"}, "", 90 * time.Second},
		"an absurd time":            {429, map[string]string{"Retry-After": "999999"}, "", rateLimitMax},
		"no time given":             {403, nil, "You have exceeded a secondary rate limit", rateLimitDefault},
	} {
		t.Run(name, func(t *testing.T) {
			resp := &http.Response{StatusCode: c.status, Header: http.Header{}}
			for k, v := range c.header {
				resp.Header.Set(k, v)
			}
			err := rateLimited("GET", "/x", resp, []byte(c.body), now)
			if c.want == 0 {
				assert.Nil(t, err)
				return
			}
			require.NotNil(t, err)
			assert.Equal(t, c.want, err.RetryAfter())
		})
	}
}

// A rate limit while the token is made passes; "no access" would not.
func TestMint_RateLimitIsNotNoAccess(t *testing.T) {
	b64, _ := testKey(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"id":42}`))
			return
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	_, err := tierFiles(t, srv, b64).ReadTierFile(context.Background(), "alice", "acme/portal", "")
	var limited *RateLimitError
	require.ErrorAs(t, err, &limited)
	assert.False(t, errors.Is(err, ErrAppNoAccess))
}
