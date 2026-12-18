package apps

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

// mockMongoPinger implements mongoPinger for testing.
type mockMongoPinger struct {
	err error
}

func (m *mockMongoPinger) Ping(_ context.Context, _ *readpref.ReadPref) error {
	return m.err
}

// mockRedisPinger implements redisPinger for testing.
type mockRedisPinger struct {
	err error
}

func (m *mockRedisPinger) Ping(ctx context.Context) *redis.StatusCmd {
	cmd := redis.NewStatusCmd(ctx)
	if m.err != nil {
		cmd.SetErr(m.err)
	} else {
		cmd.SetVal("PONG")
	}

	return cmd
}

func TestHealthHandler_ReturnsOK(t *testing.T) {
	app := fiber.New()
	app.Get("/healthz", healthHandler)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"status":"ok"`)
}

func TestReadyHandler_AllAvailable(t *testing.T) {
	app := fiber.New()
	app.Get("/ready", readyHandler(&mockMongoPinger{}, &mockRedisPinger{}))

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"status":"ready"`)
}

func TestReadyHandler_MongoUnavailable(t *testing.T) {
	app := fiber.New()
	app.Get("/ready", readyHandler(
		&mockMongoPinger{err: errors.New("connection refused")},
		&mockRedisPinger{},
	))

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "mongodb unreachable")
}

func TestReadyHandler_RedisUnavailable(t *testing.T) {
	app := fiber.New()
	app.Get("/ready", readyHandler(
		&mockMongoPinger{},
		&mockRedisPinger{err: errors.New("connection refused")},
	))

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := app.Test(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "redis unreachable")
}
