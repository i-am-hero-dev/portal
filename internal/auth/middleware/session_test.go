package middleware

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/redisstat"
)

// A request signed with a key has no browser session: nothing is read from or
// written to Redis for it. Every other request keeps its session, and its
// Redis calls are counted.
func TestSessionMiddleware_KeyRequestsHaveNoSession(t *testing.T) {
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	rdb.AddHook(redisstat.Hook{})

	var ops *redisstat.Stats
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		ctx, s := redisstat.With(c.Context())
		ops = s
		c.SetContext(ctx)
		return c.Next()
	})
	cfg := &config.Config{}
	cfg.Session.MaxAge = 3600
	app.Use(NewSessionMiddleware(cfg, rdb, func(p string) bool { return strings.HasPrefix(p, "/api/v1/") }))
	app.Get("/login", func(c fiber.Ctx) error {
		session.FromContext(c).Set(SessionKeyUserID, "alice")
		return c.SendStatus(200)
	})
	app.Get("/*", func(c fiber.Ctx) error { return c.SendString(GetUserIDFromSession(c)) })
	get := func(path, bearer string, cookie *http.Cookie) (string, []*http.Cookie) {
		req := httptest.NewRequest("GET", path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := app.Test(req, dockertool.RequestLimit)
		require.NoError(t, err)
		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
		return string(body), resp.Cookies()
	}

	_, cookies := get("/api/v1/tasks", "ihr_x", nil)
	assert.Empty(t, cookies)
	assert.Empty(t, mr.Keys(), "no empty session is stored for a key")
	assert.Zero(t, ops.Ops())

	_, login := get("/login", "", nil)
	require.Len(t, login, 1)
	assert.Equal(t, sessionCookie, login[0].Name)
	assert.NotZero(t, ops.Ops(), "the session's Redis calls are counted")

	who, _ := get("/api/v1/tasks", "", login[0])
	assert.Equal(t, "alice", who)
	who, _ = get("/api/v1/tasks", "ihr_x", login[0])
	assert.Equal(t, "alice", who, "a cookie next to a key still counts")
	_, cookies = get("/settings", "ihr_x", nil)
	assert.NotEmpty(t, cookies, "a path keys may not call keeps its session")
}
