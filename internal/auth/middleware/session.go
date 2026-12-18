// Package middleware provides authentication and session middleware for Fiber.
package middleware

import (
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	fiberredis "github.com/gofiber/storage/redis/v3"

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

// NewSessionMiddleware creates a Fiber session middleware backed by Redis.
// Uses the same Redis URI as the shared redis.Client to avoid duplicate connections.
func NewSessionMiddleware(cfg *config.Config) fiber.Handler {
	redisStorage := fiberredis.New(fiberredis.Config{
		URL: cfg.Redis.URI,
	})

	SetSecureCookies(cfg.App.SecureCookies())
	sessionCfg := session.Config{
		Storage:        redisStorage,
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
