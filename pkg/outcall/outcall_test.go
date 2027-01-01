package outcall

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

func TestCall_End_Levels(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	ctx := logctx.New(context.Background())
	log := zap.New(core)

	Start(ctx, log, "anthropic", "complete", 0).End(nil, zap.Int64("tokens_in", 10))
	slow := Start(ctx, log, "anthropic", "complete", time.Millisecond)
	time.Sleep(5 * time.Millisecond)
	slow.End(nil)
	Start(ctx, log, "github", "GET", 0).End(fmt.Errorf("send to alice@example.com: %w", io.ErrUnexpectedEOF))

	all := logs.All()
	require.Len(t, all, 3)
	assert.Equal(t, zap.InfoLevel, all[0].Level)
	assert.Equal(t, logctx.TraceID(ctx), all[0].ContextMap()["trace_id"])
	assert.EqualValues(t, 10, all[0].ContextMap()["tokens_in"])
	assert.Equal(t, "slow outbound call", all[1].Message)
	assert.Equal(t, "outbound call failed", all[2].Message)
	assert.Equal(t, "*errors.errorString", all[2].ContextMap()["error_kind"])
	for k, v := range all[2].ContextMap() {
		assert.NotContains(t, fmt.Sprint(v), "alice", k)
	}
}

func TestTransport_LogsWithoutQueryOrBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("hello"))
	}))
	defer srv.Close()

	core, logs := observer.New(zap.InfoLevel)
	c := &http.Client{Transport: &Transport{Log: zap.New(core), Target: "github"}}

	for _, path := range []string{"/ok?token=SECRET", "/boom"} {
		req, err := http.NewRequestWithContext(logctx.New(context.Background()), http.MethodPost,
			srv.URL+path, strings.NewReader("body-secret"))
		require.NoError(t, err)
		resp, err := c.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
	}

	all := logs.All()
	require.Len(t, all, 2)
	m := all[0].ContextMap()
	assert.Equal(t, "/ok", m["path"])
	assert.EqualValues(t, 200, m["status"])
	assert.EqualValues(t, 11, m["req_bytes"])
	assert.NotEmpty(t, m["trace_id"])
	assert.Equal(t, "outbound call failed", all[1].Message, "5xx counts as failed")
	for _, e := range all {
		assert.NotContains(t, e.Message+strings.Join(keys(e.ContextMap()), ","), "SECRET")
	}
}

func keys(m map[string]any) []string {
	var out []string
	for k, v := range m {
		if s, ok := v.(string); ok {
			out = append(out, k, s)
		}
	}
	return out
}

func TestTransport_HostOnlyHidesPath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	core, logs := observer.New(zap.InfoLevel)
	c := &http.Client{Transport: &Transport{Log: zap.New(core), Target: "webhook", HostOnly: true}}
	resp, err := c.Get(srv.URL + "/hooks/in/secret-token")
	require.NoError(t, err)
	_ = resp.Body.Close()
	require.Equal(t, 1, logs.Len())
	assert.NotContains(t, logs.All()[0].ContextMap(), "path")
}

func TestErrKind(t *testing.T) {
	assert.Empty(t, ErrKind(nil))
	assert.Equal(t, "timeout", ErrKind(fmt.Errorf("call alice@example.com: %w", context.DeadlineExceeded)))
	assert.Equal(t, "canceled", ErrKind(context.Canceled))
	assert.Equal(t, "NOT_FOUND", ErrKind(errx.NotFound("task DEMO-1")))
	assert.Equal(t, "*errors.errorString", ErrKind(fmt.Errorf("x: %w", io.EOF)))
}
