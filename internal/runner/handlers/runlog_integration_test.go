//go:build integration

package handlers_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/handlers"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/runner/storage"
)

// postsLimit allows n posts, then says no (the per-run rate limit).
type postsLimit struct{ left atomic.Int64 }

func (p *postsLimit) Allow(context.Context, string, int64, time.Duration) (bool, error) {
	return p.left.Add(-1) >= 0, nil
}

func TestRunLog_RunnerPostsOutput_TaskPageShowsItEscaped(t *testing.T) {
	var tasks *fakeTasks
	limit := &postsLimit{}
	limit.left.Store(1000)
	runSetup = []func(*handlers.Handler){func(h *handlers.Handler) {
		st := storage.NewRunLogStorage(lastSession)
		require.NoError(t, st.EnsureIndexes(context.Background()))
		h.SetRunLogs(service.NewRunLogs(st, lastRuns, taskLookup{&tasks}, limit, zap.NewNop()))
	}}
	t.Cleanup(func() { runSetup = nil })
	e, tk := runEnv(t)
	tasks = tk
	tok, other := e.pairAs(t, "alice"), e.pairAs(t, "alice")
	task := tasks.add("HERO-1")
	code, body := e.do(t, formReq(http.MethodPost, "/tasks/"+task.ID.Hex()+"/runs/auto", nil, "alice"))
	require.Equal(t, http.StatusOK, code, body)
	_, run := e.lease(t, tok)

	fragment := "/tasks/" + task.ID.Hex() + "/runs/log"
	_, page := e.do(t, formReq(http.MethodGet, fragment, nil, "alice"))
	require.Contains(t, page, "no output yet", "a live run without output is one dim line")
	require.Contains(t, page, `hx-trigger="run-log-`+task.ID.Hex()+` from:body`, "pushed, not polled")
	require.Contains(t, page, "t-fresh", "the freshness dot is in the header")
	require.NotContains(t, page, "REFRESH", "no separate refresh button")

	post := func(token, path, text string) int {
		r := httptest.NewRequest(http.MethodPost, fmt.Sprintf(proto.PathLogFmt, run.ID)+path, strings.NewReader(text))
		r.Header.Set("Content-Type", "text/plain")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		c, _ := e.do(t, r)
		return c
	}
	require.Equal(t, http.StatusUnauthorized, post("", "", "x"), "no runner token")
	require.Equal(t, http.StatusUnauthorized, post("ihrn_nope", "", "x"), "a wrong runner token")
	require.Equal(t, http.StatusNotFound, post(other, "", "x"), "another runner of the tenant")

	payload := "<img src=x onerror=alert(1)>\n<script>alert(1)</script>\n[x](javascript:alert(1))\n"
	require.Equal(t, http.StatusNoContent, post(tok, "", payload))
	_, page = e.do(t, formReq(http.MethodGet, fragment, nil, "alice"))
	require.Contains(t, page, "&lt;img src=x onerror=alert(1)&gt;")
	require.NotContains(t, page, "<img src=x")
	require.NotContains(t, page, "<script>alert")
	require.NotContains(t, page, "no output yet")

	require.Equal(t, http.StatusNoContent, post(tok, "?replace=1", "screen two\n"))
	_, page = e.do(t, formReq(http.MethodGet, fragment, nil, "alice"))
	require.Contains(t, page, "screen two")
	require.NotContains(t, page, "onerror", "replace set the whole tail")

	require.Equal(t, http.StatusRequestEntityTooLarge, post(tok, "", strings.Repeat("a", proto.MaxLogChunk+1)))
	require.Equal(t, http.StatusNoContent, post(tok, "", strings.Repeat("a", proto.MaxLogChunk)), "exactly the cap")

	// The owner's session sees only tasks it may see: an unknown task is 404.
	code, _ = e.do(t, formReq(http.MethodGet, "/tasks/6b0000000000000000000000/runs/log", nil, "alice"))
	require.Equal(t, http.StatusNotFound, code)

	limit.left.Store(1)
	require.Equal(t, http.StatusNoContent, post(tok, "", "one"))
	require.Equal(t, http.StatusTooManyRequests, post(tok, "", "two"), "per-run rate limit")

	e.report(t, tok, run.ID, "cleaned")
	require.Equal(t, http.StatusNotFound, post(tok, "", "late"), "a finished run takes no more output")
}
