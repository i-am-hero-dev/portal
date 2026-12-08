package middleware

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/tenant"
)

// TenantInjection creates middleware that sets tenantID from session.
func TenantInjection() fiber.Handler {
	return func(c fiber.Ctx) error {
		userID := GetUserIDFromSession(c)
		if userID != "" {
			// In MVP, tenantID = userID
			c.SetContext(tenant.Set(c.Context(), userID))
		}
		return c.Next()
	}
}
