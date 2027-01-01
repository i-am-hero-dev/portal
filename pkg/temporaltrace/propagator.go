// Package temporaltrace carries the logctx trace id from the process that
// starts a Temporal workflow (the hub, on an HTTP request) into the workflow
// and its activities (the waiter), and logs one line per activity with the
// correlation fields. With it, one grep on trace_id follows a request through
// both processes.
//
// The official OpenTelemetry interceptor module was not used: it is a
// separate Go module and a span tracer, while the need here is only the id
// and the log fields. A ContextPropagator (part of the SDK itself) does the
// carrying; an activity interceptor does the logging.
package temporaltrace

import (
	"context"

	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/pkg/logctx"
)

// headerKey is the Temporal header that holds the W3C traceparent value.
const headerKey = "x-traceparent"

// wfKey stores the traceparent in a workflow context, which has no
// context.Context values of its own.
type wfKey struct{}

// Propagator implements workflow.ContextPropagator. Register one instance in
// client.Options.ContextPropagators on every client (hub and worker side):
// the client that starts a workflow injects, the worker extracts.
type Propagator struct{}

var _ workflow.ContextPropagator = Propagator{}

// Inject writes the trace of a plain context (a request) into the headers.
func (Propagator) Inject(ctx context.Context, w workflow.HeaderWriter) error {
	return write(logctx.Traceparent(ctx), w)
}

// Extract restores the trace into the context an activity runs with. A start
// without a trace (a schedule, a boot-time start) leaves ctx untouched: the
// activity interceptor then derives one id from the workflow run, so all
// activities of the run share it. A fresh random id here would differ per
// activity attempt.
func (Propagator) Extract(ctx context.Context, r workflow.HeaderReader) (context.Context, error) {
	tp := read(r)
	if tp == "" {
		return ctx, nil
	}
	return logctx.FromTraceparent(ctx, tp), nil
}

// InjectFromWorkflow passes the trace on from a workflow to its activities
// and child workflows.
func (Propagator) InjectFromWorkflow(ctx workflow.Context, w workflow.HeaderWriter) error {
	tp, _ := ctx.Value(wfKey{}).(string)
	return write(tp, w)
}

// ExtractToWorkflow keeps the trace in the workflow context. Only a string is
// stored: workflow code must stay deterministic, and the header is replayed
// identically.
func (Propagator) ExtractToWorkflow(ctx workflow.Context, r workflow.HeaderReader) (workflow.Context, error) {
	return workflow.WithValue(ctx, wfKey{}, read(r)), nil
}

func write(traceparent string, w workflow.HeaderWriter) error {
	if traceparent == "" {
		return nil
	}
	p, err := converter.GetDefaultDataConverter().ToPayload(traceparent)
	if err != nil {
		return err
	}
	w.Set(headerKey, p)
	return nil
}

func read(r workflow.HeaderReader) string {
	p, ok := r.Get(headerKey)
	if !ok {
		return ""
	}
	var tp string
	if err := converter.GetDefaultDataConverter().FromPayload(p, &tp); err != nil {
		// A foreign or corrupt header is treated as absent; the caller then
		// starts a fresh trace instead of failing the workflow.
		return ""
	}
	return tp
}

// ClientPropagators returns the value for client.Options.ContextPropagators.
// Every client that starts or runs workflows needs it: without it the trace
// id stops at the process boundary.
func ClientPropagators() []workflow.ContextPropagator {
	return []workflow.ContextPropagator{Propagator{}}
}
