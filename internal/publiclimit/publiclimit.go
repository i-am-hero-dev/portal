// Package publiclimit puts an IP rate limit in front of the routes that need
// no login (sign-in, OAuth, device login, inbound webhooks, runner pairing).
// Without it anyone can hammer them: guess codes, burn SMTP quota, fill the
// database with OAuth clients (HERO-265).
//
// It is one global Fiber middleware driven by a table of rules, so the
// handlers themselves stay untouched. The counter lives in Redis (the same
// fixed-window limiter the per-user limits use).
package publiclimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	pathpkg "path"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"
)

// Limiter counts events per key in a window; entitlements.RateLimiter
// satisfies it.
type Limiter interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (ok bool, retryAfter time.Duration, err error)
}

// Rule limits one group of routes.
type Rule struct {
	Name   string // key prefix and log label
	Match  func(method, path string) bool
	Limit  int // requests per Window from one client IP
	Window time.Duration
	// Extra optionally names a second counter for the same request (per
	// email, per hook). It returns the subject ("" = none) and its limit.
	// The subject is hashed before it reaches Redis: it can be a secret.
	Extra func(c fiber.Ctx) (subject string, limit int, window time.Duration)
}

// New returns the middleware. A Redis outage fails open (logged): a limiter
// outage must not take sign-in down with it.
func New(l Limiter, log *zap.Logger, rules []Rule) fiber.Handler {
	return func(c fiber.Ctx) error {
		// Fiber routes case-insensitively and without strict trailing slashes:
		// /OAuth/register/ reaches the same handler, so rules match on the
		// normalised path or they would be bypassed (HERO-265 review).
		method, path := c.Method(), normalize(c.Path())
		for _, r := range rules {
			if !r.Match(method, path) {
				continue
			}
			if err := check(c, l, log, r.Name+":ip:"+c.IP(), r.Limit, r.Window); err != nil {
				return err
			}
			if r.Extra == nil {
				continue
			}
			if subj, limit, window := r.Extra(c); subj != "" {
				if err := check(c, l, log, r.Name+":subj:"+hash(subj), limit, window); err != nil {
					return err
				}
			}
		}
		return c.Next()
	}
}

// check counts one event and turns a refusal into a 429 with Retry-After.
func check(c fiber.Ctx, l Limiter, log *zap.Logger, key string, limit int, window time.Duration) error {
	ok, wait, err := l.Allow(c.Context(), "pub:"+key, limit, window)
	if err != nil {
		log.Warn("public rate limiter unavailable, allowing", zap.Error(err))
		return nil
	}
	if ok {
		return nil
	}
	secs := int(wait.Seconds()) + 1
	c.Set(fiber.HeaderRetryAfter, strconv.Itoa(secs))
	return fiber.NewError(http.StatusTooManyRequests, "too many requests, try again later")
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
