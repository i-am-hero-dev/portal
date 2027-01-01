// Package middleware — after_login.go sends the browser back to where a
// sign-in was needed (an OAuth consent page for an MCP client, a device approval page).
package middleware

import (
	"regexp"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// AfterLoginCookie holds the path to return to after signing in.
const AfterLoginCookie = "after_login"

// approvePath is the device sign-in approval link from a QR code.
var approvePath = regexp.MustCompile(`^/approve\?l=[0-9a-f]{32}$`)

// invitePath is a link into a shared tenant.
var invitePath = regexp.MustCompile(`^/invite\?t=[0-9a-f]{64}$`)

// AfterLoginPath returns where to go after a successful sign-in and clears
// the cookie. Only the OAuth authorize page, a device approval link and
// an invite link are accepted, so the cookie can never turn the login into an open redirect.
func AfterLoginPath(c fiber.Ctx) string {
	next := c.Cookies(AfterLoginCookie)
	if next == "" {
		return "/today"
	}
	c.ClearCookie(AfterLoginCookie)
	if strings.HasPrefix(next, "/oauth/authorize?") || approvePath.MatchString(next) || invitePath.MatchString(next) {
		return next
	}
	return "/today"
}
