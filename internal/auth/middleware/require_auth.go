package middleware

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// RequireAuth creates middleware that rejects unauthenticated requests.
func RequireAuth() fiber.Handler {
	return func(c fiber.Ctx) error {
		tid := tenant.Get(c.Context())
		if tid == "" {
			return errx.Unauthorized("authentication required")
		}
		return c.Next()
	}
}
