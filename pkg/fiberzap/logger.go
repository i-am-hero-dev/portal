// Package fiberzap provides Fiber middleware for structured logging with zap.
package fiberzap

import (
	pathpkg "path"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// New returns a Fiber middleware that logs requests using zap.
func New(log *zap.Logger) fiber.Handler {
	return func(c fiber.Ctx) error {
		start := time.Now()

		err := c.Next()

		status := c.Response().StatusCode()
		fields := []zap.Field{
			zap.String("method", c.Method()),
			zap.String("path", RedactPath(c.Path())),
			zap.Int("status", status),
			zap.Duration("latency", time.Since(start)),
			zap.String("ip", c.IP()),
		}

		switch {
		case status >= 500:
			log.Error("request", fields...)
		case status >= 400:
			log.Warn("request", fields...)
		default:
			log.Info("request", fields...)
		}

		return err
	}
}

// secretPrefixes are routes whose last path segment is a credential
// (one-time upload/download links, the inbound webhook token
// /hooks/in/ihk_…, the unguessable address of a task page /q/<slug>); the
// access log keeps only the prefix. Query strings (/approve?l=…, magic-link
// ?token=…) are never logged: only the path is.
var secretPrefixes = []string{"/uploads/", "/downloads/", "/hooks/in/", "/page-uploads/", "/q/"}

// RedactPath hides the token of a one-time link: "/downloads/abc" →
// "/downloads/…". Other paths pass unchanged. Exported so the hub error
// handler logs paths the same way.
func RedactPath(p string) string {
	// The router matches /Downloads/<tok> and //downloads/<tok> too, so the
	// check is on the lowercased, cleaned path (HERO-265 review).
	norm := pathpkg.Clean("/" + strings.ToLower(p))
	for _, pre := range secretPrefixes {
		if strings.HasPrefix(norm, pre) && len(norm) > len(pre) {
			return pre + "…"
		}
	}
	return p
}
