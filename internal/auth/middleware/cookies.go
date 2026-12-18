// Package middleware — cookies.go holds the one switch that decides whether
// the cookies of the sign-in flow carry the Secure attribute.
package middleware

import (
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/utc"
)

// secureCookies defaults to true: a forgotten wiring step must fail closed
// (cookie not sent over http), never open (cookie sent in clear text).
var secureCookies atomic.Bool

func init() { secureCookies.Store(true) }

// SetSecureCookies is called once at startup from config (APP_ENV
// development/test turn it off, everything else keeps it on). A package-level
// switch is used because the sign-in cookies are set from several packages
// (auth, oauth, devicelogin, github) that otherwise would each need the config.
func SetSecureCookies(on bool) { secureCookies.Store(on) }

// SecureCookies reports whether sign-in cookies must be marked Secure.
func SecureCookies() bool { return secureCookies.Load() }

// SetAfterLogin remembers where to send the browser once it has signed in.
// The value is re-checked by AfterLoginPath, so the cookie is never trusted.
func SetAfterLogin(c fiber.Ctx, path string) {
	c.Cookie(&fiber.Cookie{
		Name: AfterLoginCookie, Value: path, Path: "/", HTTPOnly: true, SameSite: "Lax",
		Secure: SecureCookies(), Expires: utc.Now().Add(15 * time.Minute),
	})
}
