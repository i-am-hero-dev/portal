package apps

import (
	"strings"

	"github.com/gofiber/fiber/v3"
)

// exactMetricsPath hides /metrics from every spelling except the lowercase
// one. Fiber routes case-insensitively, but the reverse-proxy gate that
// restricts /metrics to trusted IPs matches only "/metrics": "/Metrics" or
// "/METRICS" slipped past it and was served by the same handler (HERO-334).
// A 404 for the other spellings closes that gap in the app itself; the proxy
// should match case-insensitively too.
func exactMetricsPath(c fiber.Ctx) error {
	p := c.Path()
	if p != "/metrics" && strings.EqualFold(strings.Trim(p, "/"), "metrics") {
		return fiber.ErrNotFound
	}
	return c.Next()
}
