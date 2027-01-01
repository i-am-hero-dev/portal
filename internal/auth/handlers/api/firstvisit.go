package api

import (
	"net/url"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/auth/model"
	"iamhero.dev/pkg/utc"
)

// FirstVisitCookie keeps where a visitor first came from (referrer, utm_*
// and landing path) until they sign up, maybe days later and after clicking
// around. It holds no identity, only those public fields, url-encoded.
const FirstVisitCookie = "ih_fv"

// firstVisitTTL is how long a first visit counts as the source of a signup.
const firstVisitTTL = 30 * 24 * time.Hour

// maxField caps every stored field: the values are the visitor's own text.
const maxField = 200

// FirstVisit records the first page view of a browser in FirstVisitCookie.
// Only GET page loads count (not htmx fragments or assets), and a cookie
// that is already there is never overwritten: the first source wins.
// secure comes from the site's address (https): behind nginx the request
// itself is plain http, so it cannot tell.
func FirstVisit(host string, secure bool) fiber.Handler {
	return func(c fiber.Ctx) error {
		if c.Method() != fiber.MethodGet || c.Get("HX-Request") != "" || c.Cookies(FirstVisitCookie) != "" || isAsset(c.Path()) {
			return c.Next()
		}
		v := url.Values{}
		if ref := c.Get(fiber.HeaderReferer); ref != "" && !sameHost(ref, host) {
			v.Set("ref", clip(ref))
		}
		for _, k := range []string{"utm_source", "utm_medium", "utm_campaign"} {
			if q := c.Query(k); q != "" {
				v.Set(k, clip(q))
			}
		}
		v.Set("path", clip(c.Path()))
		c.Cookie(&fiber.Cookie{
			Name: FirstVisitCookie, Value: v.Encode(), Path: "/",
			Expires: utc.Now().Add(firstVisitTTL), HTTPOnly: true, Secure: secure, SameSite: fiber.CookieSameSiteLaxMode,
		})
		return c.Next()
	}
}

// signupFromRequest is what the sign-in request tells about a new user: the
// IP the hub trusts (real-IP header behind nginx), Cloudflare's country, the
// browser, and the first-visit cookie. Provider is set by the service.
func signupFromRequest(c fiber.Ctx) *model.Signup {
	ip := c.IP() // the real-IP header nginx sets
	if ip == "" {
		ip = c.RequestCtx().RemoteIP().String() // no proxy in front (local runs)
	}
	s := &model.Signup{
		IP: ip, Country: clip(c.Get("CF-IPCountry")), UserAgent: clip(c.Get(fiber.HeaderUserAgent)),
	}
	if v, err := url.ParseQuery(c.Cookies(FirstVisitCookie)); err == nil {
		s.Referrer, s.Landing = clip(v.Get("ref")), clip(v.Get("path"))
		s.UTMSource, s.UTMMedium, s.UTMCampaign = clip(v.Get("utm_source")), clip(v.Get("utm_medium")), clip(v.Get("utm_campaign"))
	}
	return s
}

// sameHost: a referrer from iamhero itself is navigation, not a source.
func sameHost(ref, host string) bool {
	u, err := url.Parse(ref)
	return err == nil && strings.EqualFold(u.Hostname(), host)
}

// isAsset skips static files and the service worker: they are not visits.
func isAsset(p string) bool {
	return strings.HasPrefix(p, "/static/") || strings.HasPrefix(p, "/api/") || p == "/sw.js" || p == "/favicon.ico"
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxField {
		return strings.ToValidUTF8(s[:maxField], "") // a cut rune is dropped
	}
	return s
}
