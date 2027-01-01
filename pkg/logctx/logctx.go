// Package logctx carries a trace id (and a few correlation fields) in a
// context.Context so every log line written for one piece of work — an HTTP
// request, the Temporal workflow it started, that workflow's activities, the
// outbound calls they make — can be found with one grep on trace_id.
//
// Ids and the traceparent wire format come from the OpenTelemetry trace API,
// so a collector or exporter can be added later without changing call sites.
// No SDK or exporter is wired: the logs are the sink.
package logctx

import (
	"context"
	"crypto/rand"
	"crypto/sha256"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"
)

type ctxKey int

const fieldsKey ctxKey = 1

// propagator parses and writes the W3C traceparent header.
var propagator = propagation.TraceContext{}

// New returns ctx carrying a fresh trace id. A context that already has one
// is returned unchanged, so nested entry points never split a trace.
func New(ctx context.Context) context.Context {
	if trace.SpanContextFromContext(ctx).HasTraceID() {
		return ctx
	}
	var tid trace.TraceID
	var sid trace.SpanID
	// crypto/rand never fails on supported platforms; a zero id would only
	// make the line look untraced, so the error is not worth a log of its own.
	_, _ = rand.Read(tid[:])
	_, _ = rand.Read(sid[:])
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled,
	})
	return trace.ContextWithSpanContext(ctx, sc)
}

// Derived returns ctx carrying a trace id computed from seed, unless ctx
// already has one. The same seed always gives the same id, so every activity
// of one workflow run (seed = workflow id + run id) logs the same trace_id
// even when nothing was propagated (schedules, boot-time starts).
func Derived(ctx context.Context, seed string) context.Context {
	if trace.SpanContextFromContext(ctx).HasTraceID() {
		return ctx
	}
	sum := sha256.Sum256([]byte(seed))
	var tid trace.TraceID
	var sid trace.SpanID
	copy(tid[:], sum[:16])
	copy(sid[:], sum[16:24])
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled})
	return trace.ContextWithSpanContext(ctx, sc)
}

// FromTraceparent returns ctx carrying the trace of an incoming W3C
// traceparent header value, or a fresh trace when the value is empty or
// malformed (an untrusted client must not be able to break logging).
func FromTraceparent(ctx context.Context, traceparent string) context.Context {
	if traceparent != "" {
		carrier := propagation.MapCarrier{"traceparent": traceparent}
		out := propagator.Extract(ctx, carrier)
		if trace.SpanContextFromContext(out).IsValid() {
			return out
		}
	}
	return New(ctx)
}

// Traceparent renders the trace in ctx as a traceparent header value, or ""
// when ctx has no trace. Used to pass the trace over a process boundary.
func Traceparent(ctx context.Context) string {
	carrier := propagation.MapCarrier{}
	propagator.Inject(ctx, carrier)
	return carrier["traceparent"]
}

// TraceID returns the 32-hex trace id in ctx, or "" when there is none.
func TraceID(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.HasTraceID() {
		return ""
	}
	return sc.TraceID().String()
}

// WithFields returns ctx that also carries fields (workflow_id, activity …)
// which L adds to every logger it builds. Fields accumulate; they never
// replace earlier ones.
func WithFields(ctx context.Context, fields ...zap.Field) context.Context {
	prev, _ := ctx.Value(fieldsKey).([]zap.Field)
	merged := make([]zap.Field, 0, len(prev)+len(fields))
	merged = append(merged, prev...)
	merged = append(merged, fields...)
	return context.WithValue(ctx, fieldsKey, merged)
}

// Fields returns the correlation fields of ctx: trace_id plus whatever
// WithFields added. Use it when a call takes fields, not a logger.
func Fields(ctx context.Context) []zap.Field {
	extra, _ := ctx.Value(fieldsKey).([]zap.Field)
	out := make([]zap.Field, 0, len(extra)+1)
	if id := TraceID(ctx); id != "" {
		out = append(out, zap.String("trace_id", id))
	}
	return append(out, extra...)
}

// L returns base with the correlation fields of ctx attached. Call it once
// at the top of a function and log through the result.
func L(ctx context.Context, base *zap.Logger) *zap.Logger {
	f := Fields(ctx)
	if len(f) == 0 {
		return base
	}
	return base.With(f...)
}

// Carry returns dst with the trace and the correlation fields of src, for a
// call that has to run on a context of its own.
func Carry(dst, src context.Context) context.Context {
	if sc := trace.SpanContextFromContext(src); sc.HasTraceID() {
		dst = trace.ContextWithSpanContext(dst, sc)
	}
	if f, ok := src.Value(fieldsKey).([]zap.Field); ok {
		dst = context.WithValue(dst, fieldsKey, f)
	}
	return dst
}

// Detach returns a background context that keeps only the trace and the
// correlation fields of ctx. For work that outlives a request: it is not
// cancelled with it, and nothing else of the request is held.
func Detach(ctx context.Context) context.Context { return Carry(context.Background(), ctx) }
