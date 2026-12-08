package entitlements

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"net/url"
	pathpkg "path"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/actor"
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
)

// exemptPrefixes are paths no plan limit applies to: probes, static files,
// the live stream (one long request, reconnects are cheap) and inbound
// webhooks (they authenticate with their own token and have no user).
var exemptPrefixes = []string{
	"/healthz", "/ready", "/version", "/metrics", "/static/", "/sw.js",
	"/events/stream", "/hooks/in/",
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
	switch {
	case path == "/mcp" || path == "/mcp/":
		return surfaceMCP
	case strings.HasPrefix(path, "/api/"):
		return surfaceAPI
	}
	return surfaceWeb
}

func rpmOf(e model.Entitlements, s surface) int {
	switch s {
	case surfaceMCP:
		return e.MCPRPM
	case surfaceAPI:
		return e.APIRPM
	}
	return e.WebRPM
}

// RateLimit returns middleware that limits requests per signed-in user (or
// per API token) on the web, /api and /mcp surfaces, by the tenant's plan.
// Register it after the auth middlewares: requests without a tenant are not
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
		acc, err := svc.Lookup(ctx, tenantID)
		if err != nil {
			log.Warn("rate limit: plan lookup failed, allowing", zap.Error(err))
			return c.Next()
		}
		s := surfaceOf(path)
		limit := rpmOf(acc.Entitlements, s)
		if limit == model.Unlimited {
			return c.Next()
		}
		// Per tenant and actor: a user's own token and the browser each get
		// their own budget, so a chatty agent cannot lock the owner out.
		who := actor.FromContext(ctx, tenantID).ID
		if cfg.visitor != nil {
			if v := cfg.visitor(ctx); v != "" {
				who = "visitor-" + v
			}
		}
		key := fmt.Sprintf("%s:%s:%s", s, tenantID, who)
		ok, wait, err := rl.Allow(ctx, key, limit, rateWindow)
		if err != nil {
			log.Warn("rate limit unavailable, allowing", zap.Error(err))
			return c.Next()
		}
		if ok {
			return c.Next()
		}
		return refuse(c, s, limit, wait)
	}
}

// RateOption customises RateLimit.
type RateOption func(*rateConfig)

type rateConfig struct {
	visitor func(ctx context.Context) string
}

// WithVisitorKey makes the limiter count by f(ctx) instead of by the actor
// when f returns a non-empty string. The demo account is one user shared by
// every visitor; keying by the visitor's session id gives each visitor their
// own budget, so one noisy visitor cannot lock the others out.
func WithVisitorKey(f func(ctx context.Context) string) RateOption {
	return func(c *rateConfig) { c.visitor = f }
}

// refuse writes the 429 answer.
func refuse(c fiber.Ctx, s surface, limit int, wait time.Duration) error {
	secs := int(math.Ceil(wait.Seconds()))
	if secs < 1 {
		secs = 1
	}
	msg := fmt.Sprintf("rate limit reached: your plan allows %d %s requests a minute, try again in %d seconds", limit, s, secs)
	c.Set(fiber.HeaderRetryAfter, strconv.Itoa(secs))
	// X-Error is the header htmx forms show next to the form (app.js).
	c.Set("X-Error", url.QueryEscape(msg))
	if s == surfaceMCP {
		return c.Status(fiber.StatusTooManyRequests).JSON(rpcError{
			JSONRPC: "2.0", ID: requestID(c.Body()),
			Error: rpcErrorBody{Code: -32000, Message: msg},
		})
	}
	if c.Get("HX-Request") == "true" {
		c.Set("Content-Type", "text/html; charset=utf-8")
		return c.Status(fiber.StatusTooManyRequests).SendString(`<p class="t-form-error" role="alert">` + html.EscapeString(msg) + `</p>`)
	}
	return c.Status(fiber.StatusTooManyRequests).JSON(apiError{Error: apiErrorBody{Code: "RATE_LIMITED", Message: msg}})
}

// rpcError is a JSON-RPC 2.0 error response.
type rpcError struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   rpcErrorBody    `json:"error"`
}

type rpcErrorBody struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// apiError mirrors the hub's JSON error shape {"error":{code,message}}.
type apiError struct {
	Error apiErrorBody `json:"error"`
}

type apiErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// requestID reads the JSON-RPC id of the refused call so the client can
// match the error to its request; a batch or unreadable body answers null.
func requestID(body []byte) json.RawMessage {
	var req struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.ID) == 0 {
		return json.RawMessage("null")
	}
	return req.ID
}

// normPath lowercases and cleans a request path the way the router matches
// it, keeping one trailing slash ("/mcp/", exempt prefixes).
func normPath(raw string) string {
	p := pathpkg.Clean("/" + strings.ToLower(raw))
	if strings.HasSuffix(raw, "/") && p != "/" {
		p += "/"
	}
	return p
}
