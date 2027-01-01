package page

import "github.com/gofiber/fiber/v3"

// Policy is the Content-Security-Policy of every response on the pages host
// that carries agent HTML. Caddy sets the same string (a test compares the
// two), so a response is sandboxed even if one layer is misconfigured.
//
//   - sandbox allow-scripts allow-popups: an opaque origin even when the URL
//     is opened directly. No allow-same-origin (no hub cookies or storage), no
//     allow-forms, no allow-top-navigation, and popups stay sandboxed.
//   - default-src 'none' plus connect-src 'none': no fetch, XHR, WebSocket or
//     beacon, so the page cannot send data out. Images, media and fonts only
//     from data: and blob: (files embedded in the page).
//   - form-action 'none' and base-uri 'none': no form submit as a channel out,
//     and no <base> tricks.
//   - frame-ancestors: only the hub's task page and the pages host's own
//     read-only wrapper may frame it.
//
// Known limit: no 'unsafe-eval', so a page cannot use eval or new Function.
// The origins are parameters because local development runs on http://
// localhost addresses; production passes https://iamhero.dev and
// https://iamhero.page.
func Policy(hubOrigin, pagesOrigin string) string {
	return "sandbox allow-scripts allow-popups; default-src 'none'; " +
		"script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
		"img-src data: blob:; media-src data: blob:; font-src data:; connect-src 'none'; " +
		"form-action 'none'; base-uri 'none'; " +
		"frame-ancestors " + hubOrigin + " " + pagesOrigin
}

// wrapperCSP is for the read-only wrapper shown when a page is opened
// directly: no script at all, only a frame of its own URL.
const wrapperCSP = "default-src 'none'; style-src 'unsafe-inline'; frame-src 'self'; " +
	"form-action 'none'; base-uri 'none'; frame-ancestors 'none'"

// notFoundCSP is for plain text answers: nothing may load.
const notFoundCSP = "default-src 'none'; sandbox; frame-ancestors 'none'"

// notFoundPageCSP is notFoundCSP plus the inline style of our own 404 page.
const notFoundPageCSP = "default-src 'none'; style-src 'unsafe-inline'; form-action 'none'; base-uri 'none'; sandbox; frame-ancestors 'none'"

// setBaseHeaders puts the headers every response on the pages host shares.
// No Set-Cookie is ever written here: the host knows no user (see host.go).
func setBaseHeaders(c fiber.Ctx, csp string) {
	c.Set("Content-Security-Policy", csp)
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Referrer-Policy", "no-referrer")
	c.Set("X-Robots-Tag", "noindex")
}
