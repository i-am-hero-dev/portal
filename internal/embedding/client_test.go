package embedding

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestClient_FallsBackWhenPrimaryFails(t *testing.T) {
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer busy.Close()
	cpu := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req embedRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		assert.Equal(t, "bge-m3", req.Model)
		_, _ = w.Write([]byte(`{"data":[{"index":1,"embedding":[2]},{"index":0,"embedding":[1]}]}`))
	}))
	defer cpu.Close()
	c, err := NewClient("bge-m3", zap.NewNop(), Endpoint{Name: "gpu-box", URL: busy.URL, Timeout: time.Second}, Endpoint{Name: "cpu", URL: cpu.URL})
	require.NoError(t, err)
	vecs, err := c.Embed(context.Background(), []string{"a", "b"})
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{1}, {2}}, vecs, "order follows index")
}

func TestClient_SkipsEmptyURLsAndErrsWhenAllDown(t *testing.T) {
	_, err := NewClient("m", zap.NewNop(), Endpoint{Name: "gpu-box"})
	require.Error(t, err)
	c, err := NewClient("m", zap.NewNop(), Endpoint{Name: "gpu-box"}, Endpoint{Name: "cpu", URL: "http://127.0.0.1:1", Timeout: 200 * time.Millisecond})
	require.NoError(t, err)
	_, err = c.Embed(context.Background(), []string{"a"})
	require.Error(t, err)
}
