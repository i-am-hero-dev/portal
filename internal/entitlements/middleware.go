package entitlements

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// rateWindow is the length of the rate-limit window; the plan's *_rpm
// numbers are requests per this window.
const rateWindow = time.Minute

// surface is the part of the app a request hits; each has its own limit.
type surface string

const (
	surfaceWeb surface = "web"
	surfaceAPI surface = "api"
	surfaceMCP surface = "mcp"
	// surfaceWebFragment is a page's own htmx fetch (a lazy block, a refresh):
	// one task page makes about 20 of them, so counting them with the pages
	// would lock a user out after a dozen page loads. They have a budget of
	// their own, fragmentFactor times the web one.
	surfaceWebFragment surface = "web-fragment"
)

// fragmentFactor is how many times the plan's web limit the page fragments
// get. A task page loads in about 20 requests; 4 times 300 a minute lets 60
// pages open in a minute while a script still cannot run past 5 times the
// plan's web limit in total.
const fragmentFactor = 4

// exemptPrefixes are paths no plan limit applies to: probes, static files,
// the live stream (one long request, reconnects are cheap) and inbound
// webhooks (they authenticate with their own token and have no user).
//
// The runner API and the agent-event ingest are machine traffic the owner's
// computers send on their own: a hook posts on every tool call of every open
// session, so a few busy sessions would pass the owner plan's 600 a minute
// cap on the shared hook token and hooks would start failing. They have
// their own limits in package publiclimit (per runner token, per hook token).
var exemptPrefixes = []string{
	"/healthz", "/ready", "/version", "/metrics", "/static/", "/sw.js",
	"/events/stream", "/hooks/in/", "/api/runner/v1/", "/api/v1/agent-events",
}

func exempt(path string) bool {
	for _, p := range exemptPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func surfaceOf(path string) surface {
	return surfaceOfRequest(path, "", "")
}

// surfaceOfRequest is surfaceOf that also tells a page fragment (a GET that
// htmx sent) from a page. The header is the client's word, which is fine: the
// fragment budget is per user too, and caps at fragmentFactor times the web
// limit.
func surfaceOfRequest(path, method, hxRequest string) surface {
	switch {
	case path == "/mcp" || path == "/mcp/":
		return surfaceMCP
	case strings.HasPrefix(path, "/api/"):
		return surfaceAPI
	}
	if method == fiber.MethodGet && hxRequest == "true" {
		return surfaceWebFragment
	}
	return surfaceWeb
}

func rpmOf(e model.Entitlements, s surface) int {
	switch s {
	case surfaceMCP:
		return e.MCPRPM
	case surfaceAPI:
		return e.APIRPM
	case surfaceWebFragment:
		if e.WebRPM == model.Unlimited {
			return e.WebRPM
		}
		return e.WebRPM * fragmentFactor
	}
	return e.WebRPM
}

// RateLimit returns middleware that limits requests per signed-in user (or
// per API token) on the web, /api and /mcp surfaces, by the person's plan (web, demo) and the
// user's rate level (API and MCP of every other plan). Register it after the auth middlewares: requests without a tenant are not
// limited here (public pages and the login flow have their own brakes).
//
// A refused request gets 429 with Retry-After and an X-Error message; /mcp
// gets a JSON-RPC error body with the same text, because an MCP client shows
// the JSON-RPC message, not HTTP headers. An unreachable Redis or plan
// lookup lets the request through (logged): a limiter outage must not take
// the app down.
//
// A shared account (the demo, HERO-259) has many people behind one user, so
// WithVisitorKey lets the caller name who is really asking.
func RateLimit(svc *Service, rl RateLimiter, log *zap.Logger, opts ...RateOption) fiber.Handler {
	var cfg rateConfig
	for _, o := range opts {
		o(&cfg)
	}
	return func(c fiber.Ctx) error {
		// Lowercased and cleaned, as the router matches: /API/v1/… must count
		// as the API surface, not the web one (HERO-265 review).
		path := normPath(c.Path())
		ctx := c.Context()
		tenantID := tenant.Get(ctx)
		if tenantID == "" || exempt(path) {
			return c.Next()
		}
		// A request is one person's, whichever tenant they work in.
		person := actor.OwnerOr(ctx, tenantID)
		acc, err := svc.Lookup(ctx, person)
		if err != nil {
			logctx.L(ctx, log).Warn("rate limit: plan lookup failed, allowing", zap.Error(err))
			return c.Next()
		}
		s := surfaceOfRequest(path, c.Method(), c.Get("HX-Request"))
		tier := model.RateSimple
		if acc.Entitlements.RateByTier && (s == surfaceAPI || s == surfaceMCP) {
			if tier, err = svc.RateTier(ctx, person); err != nil {
				// Fail to the lower level: a limiter outage must not raise limits.
				logctx.L(ctx, log).Warn("rate limit: level lookup failed, using simple", zap.Error(err))
			}
		}
		limit := rpmFor(acc.Entitlements, s, tier)
		if limit == model.Unlimited {
			return c.Next()
		}
		// Per person and actor: a user's own token and the browser each get
		// their own budget, so a chatty agent cannot lock the owner out.
		who := actor.FromContext(ctx, tenantID).ID
		if cfg.visitor != nil {
			if v := cfg.visitor(ctx); v != "" {
				who = "visitor-" + v
			}
		}
		key := fmt.Sprintf("%s:%s:%s", s, person, who)
		ok, wait, err := rl.Allow(ctx, key, limit, rateWindow)
		if err != nil {
			logctx.L(ctx, log).Warn("rate limit unavailable, allowing", zap.Error(err))
			return c.Next()
		}
		if ok {
			return c.Next()
		}
		// Name the limiter and the key kind only: no user id, token or path.
		logctx.L(ctx, log).Warn("rate limit refused", zap.String("limiter", "plan:"+string(s)), zap.String("keyKind", "user"), zap.Int("limit", limit))
		if cfg.onRefused != nil {
			cfg.onRefused(ctx, "plan:"+string(s), "user")
		}
		return refuse(c, s, limit, wait)
	}
}

// RateOption customises RateLimit.
type RateOption func(*rateConfig)

type rateConfig struct {
	visitor   func(ctx context.Context) string
	onRefused func(ctx context.Context, limiter, keyKind string)
}

// WithOnRefused calls f for every refused request, so the owner can be told
// (it must throttle itself). It gets the limiter name and the key kind, never
// the user.
func WithOnRefused(f func(ctx context.Context, limiter, keyKind string)) RateOption {
	return func(c *rateConfig) { c.onRefused = f }
}

// WithVisitorKey makes the limiter count by f(ctx) instead of by the actor
// when f returns a non-empty string. The demo account is one user shared by
// every visitor; keying by the visitor's session id gives each visitor their
// own budget, so one noisy visitor cannot lock the others out.
func WithVisitorKey(f func(ctx context.Context) string) RateOption {
	return func(c *rateConfig) { c.visitor = f }
}
