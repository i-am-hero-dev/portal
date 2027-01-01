package runnercli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/utc"
)

const approvalPath = proto.APIPrefix + "runs/run1/approval"

// pauseHub refuses the next requests of the paths in refuse, with that Retry-After.
type pauseHub struct {
	mu     sync.Mutex
	refuse map[string]string
	answer map[string]string
	seen   []string
}

func (h *pauseHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	h.mu.Lock()
	h.seen = append(h.seen, path)
	after, refused := h.refuse[path]
	delete(h.refuse, path)
	body := h.answer[path]
	h.mu.Unlock()
	if refused {
		if after != "" {
			w.Header().Set("Retry-After", after)
		}
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	if body == "" {
		body = "{}"
	}
	_, _ = w.Write([]byte(body)) //nolint:errcheck // the client sees a cut answer
}

func (h *pauseHub) sent() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.seen...)
}

func pausedClient(t *testing.T, refuse map[string]string) (*Client, *pauseHub, func(time.Duration)) {
	t.Helper()
	hub := &pauseHub{refuse: refuse, answer: map[string]string{}}
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, "ihrn_test")
	var mu sync.Mutex
	var moved time.Duration
	start := utc.Now()
	c.pause.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return start.Add(moved)
	}
	return c, hub, func(to time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		moved = to
	}
}

// send has less time than any named wait: what may not go out yet is refused at once.
func send(c *Client, path string) error {
	return sendAs(c, path, struct{}{})
}

func sendAs(c *Client, path string, body any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	var out struct{}
	return c.post(ctx, path, body, &out)
}

func requireRefused(t *testing.T, err error) {
	t.Helper()
	var he *HubError
	require.ErrorAs(t, err, &he)
	require.Equal(t, http.StatusTooManyRequests, he.Status)
}

func TestHubPause_NothingIsSentBeforeTheNamedTime(t *testing.T) {
	for _, secs := range []int{9, 29} {
		named := time.Duration(secs) * time.Second
		c, hub, at := pausedClient(t, map[string]string{approvalPath: strconv.Itoa(secs)})
		requireRefused(t, send(c, approvalPath))
		at(named - time.Millisecond)
		requireRefused(t, send(c, approvalPath))
		requireRefused(t, send(c, proto.PathLease))
		assert.Len(t, hub.sent(), 1)
		at(named + pauseJitter)
		require.NoError(t, send(c, approvalPath))
		assert.Len(t, hub.sent(), 2)
	}
}

func TestHubPause_AWaitingTokenSeesALaterRefusal(t *testing.T) {
	c, hub, _ := pausedClient(t, nil)
	c.pause.now = utc.Now
	c.pause.close(bucketAPI, "1")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	go func() {
		time.Sleep(200 * time.Millisecond)
		c.pause.close(bucketAPI, "29")
	}()
	_, err := c.PullToken(ctx, "run1", "acme/app")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Empty(t, hub.sent())
}

func TestHubPause_AShorterRefusalShortensNothing(t *testing.T) {
	c, hub, at := pausedClient(t, nil)
	c.pause.close(bucketAPI, "29")
	c.pause.close(bucketAPI, "2")
	at(20 * time.Second)
	requireRefused(t, send(c, proto.PathLease))
	assert.Empty(t, hub.sent())
}

func TestHubPause_BeatsHaveTheirOwnGate(t *testing.T) {
	report := proto.APIPrefix + "runs/run1/report"
	c, hub, at := pausedClient(t, map[string]string{approvalPath: "9", report: "9"})
	requireRefused(t, send(c, approvalPath))
	require.NoError(t, send(c, proto.PathHello))
	requireRefused(t, send(c, report))
	requireRefused(t, send(c, proto.PathHello))
	assert.Equal(t, []string{approvalPath, proto.PathHello, report}, hub.sent())

	at(time.Minute)
	hub.refuse[report] = "9"
	requireRefused(t, send(c, report))
	require.NoError(t, send(c, approvalPath), "a refused beat stops only beats")
}

func TestHubPause_ARefusalWithoutATimeClosesNothing(t *testing.T) {
	for _, after := range []string{"", "soon", "0", "-3"} {
		c, hub, _ := pausedClient(t, map[string]string{approvalPath: after})
		requireRefused(t, send(c, approvalPath))
		require.NoError(t, send(c, approvalPath), "Retry-After %q", after)
		assert.Len(t, hub.sent(), 2)
	}
}

func TestHubPause_AGivenUpTokenHoldsNobody(t *testing.T) {
	c, hub, at := pausedClient(t, nil)
	c.pause.close(bucketAPI, "9")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.PullToken(ctx, "run1", "acme/app")
	require.ErrorIs(t, err, context.Canceled)
	at(time.Minute)
	require.NoError(t, send(c, proto.PathLease))
	assert.Len(t, hub.sent(), 1)
}
