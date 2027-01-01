// Package publiclimit puts an IP rate limit in front of the routes that need
// no login (sign-in, OAuth, device login, inbound webhooks, runner pairing).
// Without it anyone can hammer them: guess codes, burn SMTP quota, fill the
// database with OAuth clients (HERO-265).
//
// It is Fiber middleware driven by a table of rules, so the handlers
// themselves stay untouched. A signed-in request (session or API token) is
// counted per user, only anonymous traffic per IP, so people behind one NAT
// do not block each other. The counter lives in Redis (the same
// fixed-window limiter the per-user limits use).
package publiclimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"net/url"
	pathpkg "path"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/fiberzap"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Limiter counts events per key in a window; entitlements.RateLimiter
// satisfies it.
type Limiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (ok bool, retryAfter time.Duration, err error)
}

// Key kinds, used in Redis keys, logs and the owner notification.
const (
	KindUser = "user" // signed in: session or API token
	KindIP   = "ip"   // anonymous
)

// Rule limits one group of routes.
type Rule struct {
	Name string // key prefix and log label
	// Early rules run before the session and token middlewares (webhooks and
	// runner routes are registered ahead of them), so they only ever see
	// anonymous traffic. The other rules run after them, where the user is
	// known.
	Early bool
	Match func(method, path string) bool
	// Limit per Window from one client IP: the bucket of anonymous traffic.
	// People behind one NAT share it, so it is loose for humans.
	Limit  int
	Window time.Duration
	// UserLimit per Window from one signed-in user or API token (0 = signed-in
	// traffic uses the IP bucket). Generous: signed-in traffic is rarely a bot.
	UserLimit int
	// Extra optionally names a second counter for the same request (per
	// email, per hook, per link token). It returns the subject ("" = none)
	// and its limit. The subject is hashed before it reaches Redis: it can be
	// a secret.
	Extra     func(c fiber.Ctx) (subject string, limit int, window time.Duration)
	ExtraKind string // what the subject is ("email", "hook"); default "subject"
}

// Option customises the middleware.
type Option func(*mw)

// WithVisitorKey counts by f(ctx) instead of the actor when it returns a
// non-empty string (the shared demo account has one user for many visitors).
func WithVisitorKey(f func(ctx context.Context) string) Option {
	return func(m *mw) { m.visitor = f }
}

// WithNotifier reports every refusal; it must throttle itself.
func WithNotifier(n Notifier) Option { return func(m *mw) { m.notify = n } }

type mw struct {
	l       Limiter
	log     *zap.Logger
	rules   []Rule
	visitor func(ctx context.Context) string
	notify  Notifier
}

// NewEarly returns the middleware for the Early rules. Register it before
// everything else. A Redis outage fails open (logged): a limiter outage must
// not take sign-in down with it.
func NewEarly(l Limiter, log *zap.Logger, rules []Rule, opts ...Option) fiber.Handler {
	return build(l, log, rules, true, opts)
}

// NewLate returns the middleware for the other rules. Register it after the
// auth middlewares: it limits signed-in requests per user and only
// anonymous ones per IP.
func NewLate(l Limiter, log *zap.Logger, rules []Rule, opts ...Option) fiber.Handler {
	return build(l, log, rules, false, opts)
}

func build(l Limiter, log *zap.Logger, rules []Rule, early bool, opts []Option) fiber.Handler {
	m := &mw{l: l, log: log}
	for _, r := range rules {
		if r.Early == early {
			m.rules = append(m.rules, r)
		}
	}
	for _, o := range opts {
		o(m)
	}
	return m.handle
}

func (m *mw) handle(c fiber.Ctx) error {
	// Fiber routes case-insensitively and without strict trailing slashes:
	// /OAuth/register/ reaches the same handler, so rules match on the
	// normalised path or they would be bypassed (HERO-265 review).
	method, path := c.Method(), normalize(c.Path())
	for _, r := range m.rules {
		if !r.Match(method, path) {
			continue
		}
		key, kind, limit := "ip:"+c.IP(), KindIP, r.Limit
		if who := m.identity(c); who != "" && r.UserLimit > 0 {
			key, kind, limit = "user:"+hash(who), KindUser, r.UserLimit
		}
		if wait, ok := m.count(c, r.Name+":"+key, limit, r.Window); !ok {
			return m.refuse(c, r.Name, kind, wait)
		}
		if r.Extra == nil {
			continue
		}
		if subj, lim, window := r.Extra(c); subj != "" {
			if wait, ok := m.count(c, r.Name+":subj:"+hash(subj), lim, window); !ok {
				kind := r.ExtraKind
				if kind == "" {
					kind = "subject"
				}
				return m.refuse(c, r.Name, kind, wait)
			}
		}
	}
	return c.Next()
}

// identity is who a signed-in request belongs to ("" = anonymous): the
// person plus the actor, so a user's browser and each of their API tokens
// have their own budget, like the plan limiter in package entitlements. The
// tenant is not in it: working in another tenant gives no new budget.
func (m *mw) identity(c fiber.Ctx) string {
	ctx := c.Context()
	tid := tenant.Get(ctx)
	if tid == "" {
		return ""
	}
	if m.visitor != nil {
		if v := m.visitor(ctx); v != "" {
			return tid + ":visitor-" + v
		}
	}
	person := actor.OwnerOr(ctx, tid)
	return person + ":" + actor.FromContext(ctx, person).ID
}

// count adds one event; a limiter outage allows the request.
func (m *mw) count(c fiber.Ctx, key string, limit int, window time.Duration) (time.Duration, bool) {
	ok, wait, err := m.l.Allow(c.Context(), "pub:"+key, limit, window)
	if err != nil {
		logctx.L(c.Context(), m.log).Warn("public rate limiter unavailable, allowing", zap.Error(err))
		return 0, true
	}
	return wait, ok
}

// refuse answers 429. Retry-After is for clients, X-Error is the text the
// htmx layer shows (static/js/app.js); the hub error handler renders the
// body for htmx, pages and API alike. The log line and the owner
// notification carry the limiter name and the key kind only: a path or an IP
// could hold a token.
func (m *mw) refuse(c fiber.Ctx, name, kind string, wait time.Duration) error {
	secs := max(1, int(math.Ceil(wait.Seconds())))
	msg := fmt.Sprintf("Too many requests, try again in %d s", secs)
	c.Set(fiber.HeaderRetryAfter, strconv.Itoa(secs))
	c.Set("X-Error", url.QueryEscape(msg))
	fiberzap.Refused(c, name, kind)
	logctx.L(c.Context(), m.log).Warn("rate limit refused", zap.String("limiter", name), zap.String("keyKind", kind), zap.Int("retryAfterSec", secs))
	if m.notify != nil {
		m.notify.Refused(c.Context(), name, kind)
	}
	return fiber.NewError(http.StatusTooManyRequests, msg)
}

// hash keeps raw subjects (emails, webhook tokens) out of Redis keys.
func hash(s string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(s)))
	return hex.EncodeToString(sum[:8])
}

// normalize lowercases the path and cleans it (no trailing slash, no "//",
// no "/./"), as the router treats those the same.
func normalize(p string) string {
	return pathpkg.Clean("/" + strings.ToLower(p))
}
