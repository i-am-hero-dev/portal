// Package apps — hub_handlers.go contains HTTP handlers and error handling for
// the hub application: health, readiness, version endpoints, and the global
// Fiber error handler that maps domain/framework errors to HTTP responses.
package apps

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"strings"

	"iamhero.dev/internal/shared/views/components"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
	"go.uber.org/zap"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/version"
)

func healthHandler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"status": "ok",
	})
}

// mongoPinger abstracts the ability to ping MongoDB, allowing the readyHandler
// to be tested without a real database connection.
type mongoPinger interface {
	Ping(ctx context.Context, rp *readpref.ReadPref) error
}

// redisPinger abstracts the ability to ping Redis, allowing the readyHandler
// to be tested without a real Redis connection.
type redisPinger interface {
	Ping(ctx context.Context) *redis.StatusCmd
}

// readyHandler returns a handler that checks dependency connectivity.
// Unlike /healthz (simple liveness), /ready verifies the app can serve traffic
// by pinging MongoDB and Redis. Returns 503 if any dependency is unreachable.
func readyHandler(mongo mongoPinger, rdb redisPinger) fiber.Handler {
	return func(c fiber.Ctx) error {
		if err := mongo.Ping(c.Context(), readpref.Primary()); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status": "unavailable",
				"reason": "mongodb unreachable",
			})
		}

		if err := rdb.Ping(c.Context()).Err(); err != nil {
			return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{
				"status": "unavailable",
				"reason": "redis unreachable",
			})
		}

		return c.JSON(fiber.Map{
			"status": "ready",
		})
	}
}

func versionHandler(c fiber.Ctx) error {
	return c.JSON(fiber.Map{
		"data": version.Info(),
	})
}

func errorHandler(log *zap.Logger) fiber.ErrorHandler {
	return func(c fiber.Ctx, err error) error {
		code := http.StatusInternalServerError
		msg := "internal server error"
		errCode := "INTERNAL_ERROR"

		var domainErr *errx.Error
		var fiberErr *fiber.Error

		switch {
		case errors.As(err, &domainErr):
			code = errx.HTTPStatus(err)
			errCode = errx.ErrorCode(err)
			if domainErr.Kind() != errx.KindInternal {
				msg = domainErr.Error()
			}
		case errors.As(err, &fiberErr):
			code = fiberErr.Code
			msg = fiberErr.Message
			errCode = http.StatusText(code)
		}

		// Log auth errors at warn level to reduce noise from bots and crawlers.
		switch code {
		case http.StatusUnauthorized, http.StatusForbidden:
			log.Warn("request rejected",
				zap.String("path", fiberzap.RedactPath(c.Path())),
				zap.String("method", c.Method()),
				zap.Int("status", code),
			)
		case http.StatusTooManyRequests:
			// The limiter that refused already logged its name at warn.
			log.Debug("request rate limited", zap.String("method", c.Method()), zap.Int("status", code))
		default:
			log.Error("request error",
				zap.Error(err),
				zap.String("path", fiberzap.RedactPath(c.Path())),
				zap.String("method", c.Method()),
				zap.Int("status", code),
			)
		}

		// For HTMX requests or browser page navigations (Accept: text/html),
		// return an HTML error response instead of JSON.
		accept := c.Get("Accept")
		isHTMX := c.Get("HX-Request") == "true"
		wantsHTML := strings.Contains(accept, "text/html")

		// Signed out (expired or unreadable session): send people to the
		// login page instead of an error page. htmx gets HX-Redirect so the
		// whole page moves, not just the swapped fragment.
		if code == http.StatusUnauthorized && c.Get(fiber.HeaderAuthorization) == "" {
			if isHTMX {
				c.Set("HX-Redirect", "/login")
				return c.SendStatus(http.StatusUnauthorized)
			}
			if wantsHTML && c.Method() == fiber.MethodGet {
				return c.Redirect().To("/login")
			}
		}

		if isHTMX || wantsHTML {
			c.Set("Content-Type", "text/html; charset=utf-8")
			// htmx forms show this next to the form (static/js/app.js,
			// htmx:responseError); URL-encoded so any text fits a header.
			c.Set("X-Error", url.QueryEscape(msg))
			if isHTMX {
				// A fragment: escaped text (msg may echo user input).
				body := fmt.Sprintf(`<p class="t-form-error" role="alert">%s</p>`, html.EscapeString(msg))
				return c.Status(code).SendString(body)
			}
			// A page load: the full error page (templ escapes msg).
			c.Status(code)
			return components.ErrorPage(code, http.StatusText(code), pageMessage(code, msg)).Render(c.Context(), c)
		}

		return c.Status(code).JSON(fiber.Map{
			"error": fiber.Map{
				"code":    errCode,
				"message": msg,
			},
		})
	}
}

// pageMessage turns bare status texts into a sentence for the error page.
func pageMessage(code int, msg string) string {
	if msg != http.StatusText(code) && msg != "internal server error" {
		return msg
	}
	switch code {
	case http.StatusNotFound:
		return "This page does not exist, or it was moved."
	case http.StatusForbidden:
		return "You do not have access to this page."
	case http.StatusInternalServerError:
		return "Something went wrong on our side. Try again in a minute."
	}
	return msg
}
