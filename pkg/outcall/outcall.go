// Package outcall writes one log line per call to an outside service (LLM,
// GitHub, webhook, mail): target, duration, outcome and sizes. The line
// carries the trace fields of the context, so a slow or failed call shows up
// in the same grep as the request or activity that made it.
//
// What is never logged: request or response bodies, headers, query strings,
// credentials, error messages. Only counts and the error kind.
package outcall

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// DefaultSlow is the duration after which a successful call is logged as
// slow (warn) instead of info.
const DefaultSlow = 5 * time.Second

// Call is one in-flight outbound call. Start it before the call, End it after.
type Call struct {
	ctx    context.Context
	log    *zap.Logger
	target string
	op     string
	slow   time.Duration
	start  time.Time
}

// Start begins timing a call to target ("anthropic", "github") doing op
// ("complete", "GET /repos/{}/contents"). slow <= 0 means DefaultSlow.
func Start(ctx context.Context, log *zap.Logger, target, op string, slow time.Duration) *Call {
	if slow <= 0 {
		slow = DefaultSlow
	}
	return &Call{ctx: ctx, log: log, target: target, op: op, slow: slow, start: time.Now()}
}

// End writes the line: info on success, warn on error or when slower than
// the limit. extra carries sizes, status or token counts. It returns the
// elapsed time for callers that also want it.
func (c *Call) End(err error, extra ...zap.Field) time.Duration {
	took := time.Since(c.start)
	fields := make([]zap.Field, 0, len(extra)+6)
	fields = append(fields,
		zap.String("target", c.target),
		zap.String("op", c.op),
		zap.Duration("took", took),
	)
	fields = append(fields, extra...)
	fields = append(fields, logctx.Fields(c.ctx)...)

	switch {
	case err != nil:
		c.log.Warn("outbound call failed", append(fields, zap.String("error_kind", ErrKind(err)))...)
	case took > c.slow:
		c.log.Warn("slow outbound call", append(fields, zap.Duration("limit", c.slow))...)
	default:
		c.log.Info("outbound call", fields...)
	}
	return took
}

// ErrKind names what kind of error err is without quoting its message. Error
// texts from SDKs and the standard library echo what was sent (URLs with
// recipients, request bodies, task text), so a log line carries only the
// kind: "timeout", "canceled", an errx code, a Temporal application error
// type, or the Go type of the innermost error.
func ErrKind(err error) string {
	var typed interface{ Type() string } // temporal.ApplicationError
	var coded *errx.Error
	var netErr net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.As(err, &coded):
		return errx.ErrorCode(err)
	case errors.As(err, &typed) && typed.Type() != "":
		return typed.Type()
	case errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	}
	root := err
	for {
		next := errors.Unwrap(root)
		if next == nil {
			break
		}
		root = next
	}
	return fmt.Sprintf("%T", root)
}

// ErrChain lists the Go types of err and everything it wraps, outermost
// first. It shows where an error came from without quoting any message, so
// it is safe to log when ErrKind alone is too coarse to debug from.
func ErrChain(err error) []string {
	var out []string
	for err != nil && len(out) < 8 {
		out = append(out, fmt.Sprintf("%T", err))
		err = errors.Unwrap(err)
	}
	return out
}
