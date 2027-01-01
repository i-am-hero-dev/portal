package embedding

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/embedding/transport/mocks"
)

func answer(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

// atHost matches the request to one endpoint.
func atHost(host string) any {
	return mock.MatchedBy(func(r *http.Request) bool { return r.URL.Host == host })
}

func TestClient_FallsBackWhenPrimaryFails(t *testing.T) {
	transport := mocks.NewRoundTripper(t)
	busy := transport.EXPECT().RoundTrip(atHost("busy.example")).
		Return(answer(http.StatusServiceUnavailable, ""), nil).Once()
	transport.EXPECT().RoundTrip(atHost("cpu.example")).RunAndReturn(func(r *http.Request) (*http.Response, error) {
		var req embedRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "bge-m3", req.Model)
		return answer(http.StatusOK, `{"data":[{"index":1,"embedding":[2]},{"index":0,"embedding":[1]}]}`), nil
	}).Once().NotBefore(busy)
	c, err := NewClient("bge-m3", zap.NewNop(),
		Endpoint{Name: "gpu-box", URL: "http://busy.example", Timeout: time.Second},
		Endpoint{Name: "cpu", URL: "http://cpu.example"})
	require.NoError(t, err)
	c.http.Transport = transport
	vecs, err := c.Embed(context.Background(), []string{"a", "b"})
	require.NoError(t, err)
	assert.Equal(t, [][]float32{{1}, {2}}, vecs, "order follows index")
}

func TestClient_SkipsEmptyURLsAndErrsWhenAllDown(t *testing.T) {
	_, err := NewClient("m", zap.NewNop(), Endpoint{Name: "gpu-box"})
	require.Error(t, err)
	c, err := NewClient("m", zap.NewNop(), Endpoint{Name: "gpu-box"},
		Endpoint{Name: "cpu", URL: "http://cpu.example", Timeout: 200 * time.Millisecond})
	require.NoError(t, err)
	transport := mocks.NewRoundTripper(t)
	transport.EXPECT().RoundTrip(atHost("cpu.example")).Return(nil, errors.New("connection refused")).Once()
	c.http.Transport = transport
	_, err = c.Embed(context.Background(), []string{"a"})
	require.Error(t, err)
}
