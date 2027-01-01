package runnercli

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestLabelled(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ in, want string }{
		"a container":     {`{"Image":"redis","HostConfig":{"Memory":9007199254740993},"Labels":{"a":"b"}}`, `{"Image":"redis","HostConfig":{"Memory":9007199254740993},"Labels":{"a":"b","iamhero.test-job":"x-1"}}`},
		"no labels":       {`{"Name":"net"}`, `{"Name":"net","Labels":{"iamhero.test-job":"x-1"}}`},
		"null":            {`{"Labels":null}`, `{"Labels":{"iamhero.test-job":"x-1"}}`},
		"another case":    {`{"labels":{"iamhero.test-job":"other"}}`, `{"Labels":{"iamhero.test-job":"x-1"}}`},
		"an empty volume": {``, `{"Labels":{"iamhero.test-job":"x-1"}}`},
		"a null body":     {`null`, `{"Labels":{"iamhero.test-job":"x-1"}}`},
	} {
		got, err := labelled([]byte(tc.in), "x-1")
		require.NoError(t, err, name)
		assert.JSONEq(t, tc.want, string(got), name)
		assert.True(t, json.Valid(got))
	}
	big, err := labelled([]byte(`{"Memory":9007199254740993}`), "x-1")
	require.NoError(t, err)
	assert.Contains(t, string(big), "9007199254740993", "numbers are passed on as they are")
	_, err = labelled([]byte(`[1]`), "x-1")
	assert.Error(t, err)
}

func TestDockerCreateRe(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]bool{
		"/v1.51/containers/create": true, "/containers/create": true, "/v1.51/networks/create": true, "/v1.51/volumes/create": true,
		"/v1.51/images/create": false, "/v1.51/containers/create/start": false, "/v1.51/containers/abc/exec": false,
	} {
		assert.Equal(t, want, dockerCreateRe.MatchString(path), path)
	}
}

// A Docker that keeps connections open is left with none after a job.
func TestTestDocker_CloseLeavesNoConnection(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	open, most := map[net.Conn]bool{}, 0
	daemon := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, err := io.WriteString(w, "OK")
		assert.NoError(t, err)
	}))
	daemon.Config.ConnState = func(c net.Conn, s http.ConnState) {
		mu.Lock()
		defer mu.Unlock()
		if s == http.StateClosed {
			delete(open, c)
			return
		}
		open[c] = true
		most = max(most, len(open))
	}
	daemon.Start()
	defer daemon.Close()
	for range 3 {
		d, err := startTestDocker("tcp://"+strings.TrimPrefix(daemon.URL, "http://"), "x-1", t.TempDir(), zap.NewNop())
		require.NoError(t, err)
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", d.socket)
		}}}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://docker/_ping", http.NoBody)
		require.NoError(t, err)
		res, err := client.Do(req)
		require.NoError(t, err)
		body, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		assert.Equal(t, "OK", string(body))
		require.NoError(t, res.Body.Close())
		require.NoError(t, d.close())
		require.NoError(t, d.close(), "again")
		assert.NoFileExists(t, d.socket)
		assert.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(open) == 0 }, 5*time.Second, 10*time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 1, most)
}
