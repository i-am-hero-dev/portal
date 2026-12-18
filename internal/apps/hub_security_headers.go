package apps

import "github.com/gofiber/fiber/v3"

// securityHeaders sets the baseline browser protections on every response
// (HERO-340). A handler that needs something different (the sandboxed
// attachment and feedback downloads set their own Content-Security-Policy)
// overrides a header with c.Set after this middleware has run.
//
// script-src 'self' means: no inline <script>, no on* attributes, no hx-on, no
// eval. Templates carry data-* attributes and the behaviour lives in
// static/js (theme.js, handlers.js, app.js); htmx runs with allowEval=false
// (meta htmx-config in the layout). A new inline handler is blocked by the
// browser and shows up as a CSP violation in the console.
//
// style-src is NOT set: pages still use style="" attributes, htmx adds its
// indicator <style>, and fonts come from Google Fonts, so it needs its own pass.
//
// form-action is not set either: the OAuth consent form posts to the hub and
// is answered with a redirect to the MCP client's callback, and browsers
// apply form-action to that redirect.
//
// HSTS is left to the reverse proxy (it owns TLS).
func securityHeaders(c fiber.Ctx) error {
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("X-Frame-Options", "DENY")
	c.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	c.Set("Content-Security-Policy", hubCSP)
	return c.Next()
}

// hubCSP is the hub's baseline policy; allowPageFrames adds frame-src to it.
const hubCSP = "script-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'self'"
