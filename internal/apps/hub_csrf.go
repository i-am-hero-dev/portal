package apps

import (
	"net/url"
	"path"
	"strings"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/pkg/errx"
)

// sameOriginWrites is a second CSRF wall behind SameSite=Lax (HERO-360).
// SameSite is scoped to the registrable site, so a sibling subdomain of the
// hub's domain still gets the session cookie on a cross-origin POST. A browser
// tells the truth about where a request came from (Sec-Fetch-Site, Origin), so
// a state-changing request that carries cookies and claims another origin is
// refused.
//
// Not touched, on purpose:
//   - safe methods (GET, HEAD, OPTIONS);
//   - requests without a Cookie header: no ambient session, nothing to
//     forge (inbound webhooks, MCP/API clients, browser MCP clients using
//     bearer tokens or the OAuth token endpoint without credentials);
//   - requests with an Authorization header: a bearer token is not sent
//     by the browser on its own;
//   - sign-in callbacks (POST /auth/<provider>/callback): Apple returns with
//     response_mode=form_post, a cross-site POST from appleid.apple.com that
//     carries the oauth_state cookie. The callback is protected by that
//     single-use state (Redis GETDEL), not by the origin.
//
// A request with neither Sec-Fetch-Site nor Origin comes from a non-browser
// client and is left to the normal auth. baseURL may be empty: then only
// Sec-Fetch-Site is judged.
func sameOriginWrites(baseURL string) fiber.Handler {
	base := originOfURL(baseURL)
	return func(c fiber.Ctx) error {
		switch c.Method() {
		case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions, fiber.MethodTrace:
			return c.Next()
		}
		if c.Get(fiber.HeaderCookie) == "" || c.Get(fiber.HeaderAuthorization) != "" {
			return c.Next()
		}
		if signInCallback(c.Path()) {
			return c.Next()
		}
		if crossOrigin(c.Get("Sec-Fetch-Site"), c.Get(fiber.HeaderOrigin), base) {
			return errx.Forbidden("cross-origin request refused")
		}
		return c.Next()
	}
}

// crossOrigin judges the browser's own origin headers. Sec-Fetch-Site wins
// when present (same-origin and none, a typed address, are fine); without it
// the Origin header must equal the hub's origin.
func crossOrigin(fetchSite, origin, base string) bool {
	if fetchSite != "" {
		return fetchSite != "same-origin" && fetchSite != "none"
	}
	if origin == "" || base == "" {
		return false
	}
	return originOfURL(origin) != base
}

// originOfURL is scheme://host[:port] in lower case, "" when raw is not a URL
// ("null" and garbage therefore never equal the hub's origin).
func originOfURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// signInCallback reports whether p is /auth/<provider>/callback after
// cleaning, so /auth//apple/callback/ and /AUTH/apple/callback match too.
func signInCallback(p string) bool {
	parts := strings.Split(strings.TrimPrefix(path.Clean("/"+strings.ToLower(p)), "/"), "/")
	return len(parts) == 3 && parts[0] == "auth" && parts[1] != "" && parts[2] == "callback"
}
