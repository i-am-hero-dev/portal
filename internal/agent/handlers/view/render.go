// Package view — render.go holds the shared helper that writes a templ
// component as an HTML response, used by every agent view handler.
package view

import (
	"github.com/a-h/templ"
	"github.com/gofiber/fiber/v3"
)

// renderTempl adapts a templ component to a Fiber response.
func renderTempl(c fiber.Ctx, component templ.Component) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return component.Render(c.Context(), c)
}
