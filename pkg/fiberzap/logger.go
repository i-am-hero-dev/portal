// Package fiberzap provides Fiber middleware for structured logging with zap.
package fiberzap

import (
	"context"
	pathpkg "path"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/redisstat"
	"iamhero.dev/pkg/utc"
)

// SlowRequest is the hub's per-request server budget; a request over it is
// logged as a warning so slow paths show up without reading every line.
const SlowRequest = 80 * time.Millisecond

// Pauses says how late the process ran its goroutines in a time span, and how
// much CPU it used meanwhile (pkg/stall).
type Pauses interface {
	During(from, to time.Time) (late, cpu time.Duration)
}

// rpcMethodKey is the fiber local SetRPCMethod writes.
type rpcMethodKey struct{}

// SetRPCMethod adds rpc_method to the request's log line. An endpoint that
// serves every call on one path (POST /mcp) names the call this way, or its
// slow lines do not say what was slow.
func SetRPCMethod(c fiber.Ctx, method string) {
	c.Locals(rpcMethodKey{}, method)
}

type beganKey struct{}

// Began is when the request of ctx came in, now outside of one. What the request
// reads is not older than that.
func Began(ctx context.Context) time.Time {
	if t, ok := ctx.Value(beganKey{}).(time.Time); ok {
		return t.UTC()
	}
	return utc.Now()
}

// New returns a Fiber middleware that logs requests using zap. pauses may be
// nil; with it a slow request also says how late goroutines ran meanwhile.
func New(log *zap.Logger, pauses Pauses) fiber.Handler {
	runner := log.Named(RunnerLog)
	return func(c fiber.Ctx) error {
		start := time.Now()
		// One trace id per request: the caller's traceparent when it sent a
		// valid one, else a new id. It lives in ctx (handlers log through
		// logctx.L) and goes back in X-Trace-Id so a user report can quote it.
		ctx := logctx.FromTraceparent(c.Context(), c.Get("traceparent"))
		ctx, stats := mg.WithOpStats(ctx)
		ctx, redisStats := redisstat.With(ctx)
		ctx = context.WithValue(ctx, beganKey{}, start)
		c.SetContext(ctx)
		c.Set("X-Trace-Id", logctx.TraceID(ctx))

		err := c.Next()

		status := c.Response().StatusCode()
		if _, refused := c.Locals(refusedKey{}).(refusal); refused {
			status = fiber.StatusTooManyRequests
		}
		latency := time.Since(start)
		fields := []zap.Field{
			zap.String("trace_id", logctx.TraceID(ctx)),
			zap.String("method", c.Method()),
			zap.String("path", RedactPath(c.Path())),
			zap.Int("status", status),
			zap.Duration("latency", latency),
			// How many MongoDB commands the request ran and their summed
			// time: many ops = a query in a loop, few slow ops = an index.
			zap.Int64("mongo_ops", stats.Ops()),
			zap.Duration("mongo", stats.Time()),
			zap.Int64("redis_ops", redisStats.Ops()),
			zap.Duration("redis", redisStats.Time()),
			zap.String("ip", c.IP()),
		}

		if m, ok := c.Locals(rpcMethodKey{}).(string); ok {
			fields = append(fields, zap.String("rpc_method", m))
		}
		if slowest, ok := redisStats.Slowest(); ok && latency > SlowRequest {
			fields = append(fields,
				zap.String("redis_slowest", slowest.Command),
				zap.Duration("redis_slowest_time", slowest.Time),
				zap.Bool("redis_slowest_new_conn", slowest.NewConn))
		}
		if op, ok := stats.Slowest(); ok && latency > SlowRequest {
			fields = append(fields, zap.String("mongo_slowest", op.Command), zap.Duration("mongo_slowest_time", op.Time))
			// Which commands waited for each other: the sum above cannot tell.
			trace, left := stats.Trace()
			fields = append(fields, zap.Duration("mongo_wait", stats.Wait()), zap.Strings("mongo_trace", trace))
			if left > 0 {
				fields = append(fields, zap.Int("mongo_trace_left", left))
			}
		}
		if latency > SlowRequest && pauses != nil {
			late, cpu := pauses.During(start, start.Add(latency))
			fields = append(fields, zap.Duration("sched_late", late), zap.Duration("sched_late_cpu", cpu))
		}

		log, fields := forRoute(c, log, runner, fields)
		switch {
		case status >= 500:
			log.Error("request", fields...)
		case status >= 400:
			log.Warn("request", fields...)
		case latency > SlowRequest:
			// Over the server budget: a warning with the same fields (the
			// mongo split shows whether the time went to the database).
			log.Warn("slow request", append(fields, zap.Duration("budget", SlowRequest))...)
		default:
			log.Info("request", fields...)
		}

		return err
	}
}

// secretPrefixes are routes whose last path segment is a credential
// (one-time upload/download links, the inbound webhook token
// /hooks/in/ihk_…, the unguessable address of a task page /q/<slug>); the
// access log keeps only the prefix. Query strings (/approve?l=…, magic-link
// ?token=…) are never logged: only the path is.
var secretPrefixes = []string{"/uploads/", "/downloads/", "/hooks/in/", "/page-uploads/", "/q/"}

// RedactPath hides the token of a one-time link: "/downloads/abc" →
// "/downloads/…". Other paths pass unchanged. Exported so the hub error
// handler logs paths the same way.
func RedactPath(p string) string {
	// The router matches /Downloads/<tok> and //downloads/<tok> too, so the
	// check is on the lowercased, cleaned path (HERO-265 review).
	norm := pathpkg.Clean("/" + strings.ToLower(p))
	for _, pre := range secretPrefixes {
		if strings.HasPrefix(norm, pre) && len(norm) > len(pre) {
			return pre + "…"
		}
	}
	return p
}
