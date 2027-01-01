package push

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestBackoff_GrowsAndIsCapped(t *testing.T) {
	assert.Equal(t, 5*time.Second, Backoff(1, 0.5))
	assert.Equal(t, 10*time.Second, Backoff(2, 0.5))
	assert.Equal(t, 20*time.Second, Backoff(3, 0.5))
	assert.Equal(t, backoffCap, Backoff(50, 0.5))
	assert.Less(t, Backoff(3, 0), Backoff(3, 0.999), "jitter spreads the wait")
	assert.GreaterOrEqual(t, Backoff(50, 0), time.Duration(0.8*float64(backoffCap)))
	assert.LessOrEqual(t, Backoff(50, 0.999999), time.Duration(1.2*float64(backoffCap)))
}

// patience is for a machine whose disk is busy: a pass of a few files took over 5 s there.
// A test that passes does not wait for it.
const patience = 30 * time.Second

// eventually polls for what a background loop should have done.
func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	require.Eventually(t, ok, patience, 25*time.Millisecond, what)
}

func hostHas(r *syncRig, rel, body string) func() bool {
	return func() bool {
		b, err := os.ReadFile(filepath.Join(r.root, "work", filepath.FromSlash(rel)))
		return err == nil && string(b) == body
	}
}

func startLoop(t *testing.T, r *syncRig, noWatch bool, rescan time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	l := &Loop{Syncer: r.s, Debounce: 50 * time.Millisecond, Rescan: rescan, NoWatch: noWatch, Log: zap.NewNop(),
		Wait: func(int) time.Duration { return time.Hour }} // a retry cannot be what notices
	go func() { defer close(done); l.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

func TestLoop_FirstPassThenAChangeIsPickedUpByTheWatcher(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "one")
	startLoop(t, r, false, time.Hour) // the rescan cannot be what notices
	eventually(t, "first pass", hostHas(r, "docs/a.md", "one"))

	write(t, r.src, "docs/a.md", "two")
	eventually(t, "edit", hostHas(r, "docs/a.md", "two"))
	write(t, r.src, "docs/new/deeper/b.md", "fresh")
	eventually(t, "file in a folder created after start", hostHas(r, "docs/new/deeper/b.md", "fresh"))
}

func TestLoop_TheRescanCatchesWhatTheWatcherMissed(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "one")
	startLoop(t, r, true, 100*time.Millisecond)
	eventually(t, "first pass", hostHas(r, "docs/a.md", "one"))
	write(t, r.src, "docs/a.md", "changed while nobody watched")
	eventually(t, "rescan", hostHas(r, "docs/a.md", "changed while nobody watched"))
}

func TestLoop_RetriesAfterTheHostWasDownAndThenSendsEverything(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "x")
	var down atomic.Bool
	down.Store(true)
	var tries atomic.Int32
	gate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if down.Load() {
			tries.Add(1)
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		httputil.NewSingleHostReverseProxy(mustURL(t, r.srv.URL)).ServeHTTP(w, req)
	}))
	t.Cleanup(gate.Close)
	r.s.Client.BaseURL = gate.URL

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	l := &Loop{Syncer: r.s, NoWatch: true, Rescan: time.Hour, Log: zap.NewNop(),
		Wait: func(int) time.Duration { return 30 * time.Millisecond }}
	go func() { defer close(done); l.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	require.Eventually(t, func() bool { return tries.Load() >= 3 }, patience, 10*time.Millisecond, "keeps trying while the host is down")
	down.Store(false)
	eventually(t, "after the host is back", hostHas(r, "docs/a.md", "x"))
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	require.NoError(t, err)
	return u
}
