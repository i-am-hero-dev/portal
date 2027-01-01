// Package middleware provides authentication and session middleware for Fiber.
package middleware

import (
	"context"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	fiberredis "github.com/gofiber/storage/redis/v3"
	"github.com/redis/go-redis/v9"

	"iamhero.dev/internal/apps/config"
)

const (
	// SessionKeyUserID is the session key for user ID.
	SessionKeyUserID = "userID"
	// SessionKeyTenantID is the session key for tenant ID.
	SessionKeyTenantID = "tenantID"
	// SessionKeyEmail is the session key for email.
	SessionKeyEmail = "email"
	// SessionKeyDisplayName is the session key for display name.
	SessionKeyDisplayName = "displayName"
	// SessionKeyAvatarURL is the session key for avatar URL.
	SessionKeyAvatarURL = "avatarURL"
)

// sessionStorage keeps sessions in Redis over the hub's shared client. Fiber
// hands it the fiber.Ctx as the context; the values of the request (its Redis
// counter) are in the context inside.
type sessionStorage struct{ *fiberredis.Storage }

func requestContext(ctx context.Context) context.Context {
	if c, ok := ctx.(fiber.Ctx); ok {
		return c.Context()
	}
	return ctx
}

// GetWithContext reads a session.
func (s sessionStorage) GetWithContext(ctx context.Context, key string) ([]byte, error) {
	return s.Storage.GetWithContext(requestContext(ctx), key)
}

// SetWithContext writes a session.
func (s sessionStorage) SetWithContext(ctx context.Context, key string, val []byte, exp time.Duration) error {
	return s.Storage.SetWithContext(requestContext(ctx), key, val, exp)
}

// DeleteWithContext removes a session.
func (s sessionStorage) DeleteWithContext(ctx context.Context, key string) error {
	return s.Storage.DeleteWithContext(requestContext(ctx), key)
}

// sessionCookie is Fiber's default session cookie.
const sessionCookie = "session_id"

// keyOnly is a request that signs in with a key alone: a bearer token, no
// session cookie, a path keys may call. It has no session to read, and a new
// empty one would be written to Redis for each such request.
func keyOnly(c fiber.Ctx, keyPath func(path string) bool) bool {
	return strings.HasPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ") && c.Cookies(sessionCookie) == "" && keyPath(c.Path())
}

// NewSessionMiddleware creates a Fiber session middleware backed by Redis.
// keyPath says which paths a bearer token may call; such a request without a
// session cookie passes with no session (session.FromContext is nil).
func NewSessionMiddleware(cfg *config.Config, rdb *redis.Client, keyPath func(path string) bool) fiber.Handler {
	SetSecureCookies(cfg.App.SecureCookies())
	sessionCfg := session.Config{
		Next:           func(c fiber.Ctx) bool { return keyOnly(c, keyPath) },
		Storage:        sessionStorage{fiberredis.NewFromConnection(rdb)},
		CookieSameSite: "Lax",
		CookieSecure:   cfg.App.SecureCookies(),
		CookieHTTPOnly: true,
		IdleTimeout:    time.Duration(cfg.Session.MaxAge) * time.Second,
	}

	handler, _ := session.NewWithStore(sessionCfg)
	return handler
}

// GetUserIDFromSession extracts the user ID from the current session.
func GetUserIDFromSession(c fiber.Ctx) string {
	sess := session.FromContext(c)
	if sess == nil {
		return ""
	}
	v, ok := sess.Get(SessionKeyUserID).(string)
	if !ok {
		return ""
	}
	return v
}
