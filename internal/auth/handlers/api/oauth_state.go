package api

import (
	"crypto/subtle"
	"time"

	"github.com/gofiber/fiber/v3"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/pkg/utc"
)

// oauthStateCookie binds the OAuth `state` to the browser that started the
// sign-in. Without it the state only proves "some browser asked for this
// state": an attacker could start a login, keep the callback URL with HIS
// code and state, and get a victim to open it (login CSRF: the victim ends up
// signed in to the attacker's account). With it the callback must come from
// the browser that holds the cookie.
const (
	oauthStateCookie = "oauth_state"
	oauthStateMaxAge = 10 * time.Minute // same lifetime as the state in Redis
)

// oauthStateSameSite returns the SameSite value of the state cookie. Apple
// answers with a cross-site form POST (response_mode=form_post), and browsers
// do not send Lax cookies on a cross-site POST, so Apple needs None, which in
// turn is only accepted together with Secure. Everyone else comes back with a
// top-level GET, where Lax is enough and stricter.
func oauthStateSameSite(providerName string) string {
	if providerName == "apple" && authmw.SecureCookies() {
		return "None"
	}
	return "Lax"
}

// setOAuthStateCookie is called when the sign-in starts.
func setOAuthStateCookie(c fiber.Ctx, providerName, state string) {
	c.Cookie(&fiber.Cookie{
		Name: oauthStateCookie, Value: state, Path: "/auth/", HTTPOnly: true,
		SameSite: oauthStateSameSite(providerName), Secure: authmw.SecureCookies(),
		Expires: utc.Now().Add(oauthStateMaxAge),
	})
}

// takeOAuthStateCookie checks that the browser holds the cookie for this
// state and deletes the cookie (single use). It returns false when the cookie
// is missing or differs.
func takeOAuthStateCookie(c fiber.Ctx, providerName, state string) bool {
	got := c.Cookies(oauthStateCookie)
	c.Cookie(&fiber.Cookie{
		Name: oauthStateCookie, Value: "", Path: "/auth/", HTTPOnly: true,
		SameSite: oauthStateSameSite(providerName), Secure: authmw.SecureCookies(),
		Expires: utc.Now().Add(-time.Hour), MaxAge: -1,
	})
	if got == "" || state == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(state)) == 1
}
