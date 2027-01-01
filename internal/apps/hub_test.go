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
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"

	appmocks "iamhero.dev/internal/apps/mocks"
	"iamhero.dev/pkg/dockertool"
)

// pingers are MongoDB and Redis as the readiness check sees them, each answering with its error.
func pingers(t *testing.T, mongoErr, redisErr error) (*appmocks.MongoPinger, *appmocks.RedisPinger) {
	t.Helper()
	db, rdb := appmocks.NewMongoPinger(t), appmocks.NewRedisPinger(t)
	db.EXPECT().Ping(mock.Anything, readpref.Primary()).Return(mongoErr)
	cmd := redis.NewStatusCmd(context.Background())
	if redisErr != nil {
		cmd.SetErr(redisErr)
	} else {
		cmd.SetVal("PONG")
	}
	rdb.EXPECT().Ping(mock.Anything).Return(cmd).Maybe() // not asked after MongoDB failed
	info := redis.NewStringCmd(context.Background())
	info.SetVal("used_memory:1\r\nmaxmemory:100\r\n")
	rdb.EXPECT().Info(mock.Anything, "memory").Return(info).Maybe()
	return db, rdb
}

func TestHealthHandler_ReturnsOK(t *testing.T) {
	app := fiber.New()
	app.Get("/healthz", healthHandler)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"status":"ok"`)
}

func TestReadyHandler_AllAvailable(t *testing.T) {
	app := fiber.New()
	app.Get("/ready", readyHandler(pingers(t, nil, nil)))

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), `"status":"ready"`)
}

func TestReadyHandler_MongoUnavailable(t *testing.T) {
	app := fiber.New()
	app.Get("/ready", readyHandler(pingers(t, errors.New("connection refused"), nil)))

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "mongodb unreachable")
}

func TestReadyHandler_RedisUnavailable(t *testing.T) {
	app := fiber.New()
	app.Get("/ready", readyHandler(pingers(t, nil, errors.New("connection refused"))))

	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Contains(t, string(body), "redis unreachable")
}

// The memory of Redis is told by its state alone and the hub stays ready.
func TestReadyHandler_TellsTheRedisMemory(t *testing.T) {
	for state, info := range map[string]string{"high": "used_memory:81\r\nmaxmemory:100\r\n", "ok": "used_memory:80\r\nmaxmemory:100\r\n", "unknown": ""} {
		db, rdb := appmocks.NewMongoPinger(t), appmocks.NewRedisPinger(t)
		db.EXPECT().Ping(mock.Anything, readpref.Primary()).Return(nil)
		rdb.EXPECT().Ping(mock.Anything).Return(redis.NewStatusCmd(context.Background()))
		cmd := redis.NewStringCmd(context.Background())
		cmd.SetVal(info)
		if state == "unknown" {
			cmd.SetErr(errors.New("NOPERM secret detail"))
		}
		rdb.EXPECT().Info(mock.Anything, "memory").Return(cmd)
		app := fiber.New()
		app.Get("/ready", readyHandler(db, rdb))

		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/ready", nil), dockertool.RequestLimit)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		assert.Equal(t, http.StatusOK, resp.StatusCode, state)
		assert.JSONEq(t, `{"status":"ready","redis_memory":"`+state+`"}`, string(body))
	}
}
