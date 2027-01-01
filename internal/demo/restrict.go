package demo

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/errx"
)

// Restrict is the middleware that gives a demo session a 403 on the routes in
// demomode.Restricted: tokens, runners, webhooks, OAuth consent, push,
// profile and billing changes and the like. Register it right after the
// session guard (which marks demo sessions); requests from any other session
// pass untouched.
//
// The demo plan already refuses most of these in the services. This is the
// outer wall: one clear, actionable answer before any handler runs, and it
// also covers pages no plan limit reaches (profile email, billing, consent).
func Restrict() fiber.Handler {
	return func(c fiber.Ctx) error {
		if demomode.Active(c.Context()) && demomode.Restricted(c.Method(), c.Path()) {
			return errx.Forbidden(demomode.RestrictedMessage)
		}
		return c.Next()
	}
}
