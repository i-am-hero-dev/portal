package temporaltrace

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/temporaltest"
)

// demoActivity reports the trace id it sees, so the test can compare it with
// the one the "request" started with.
func demoActivity(ctx context.Context) (string, error) {
	return logctx.TraceID(ctx), nil
}

func demoWorkflow(ctx workflow.Context) (string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
	var out string
	err := workflow.ExecuteActivity(ctx, demoActivity).Get(ctx, &out)
	return out, err
}

func runDemo(t *testing.T, header *commonpb.Header) (string, *observer.ObservedLogs) {
	t.Helper()
	core, logs := observer.New(zap.InfoLevel)
	var ts testsuite.WorkflowTestSuite
	ts.SetContextPropagators([]workflow.ContextPropagator{Propagator{}})
	if header != nil {
		ts.SetHeader(header)
	}
	env := ts.NewTestWorkflowEnvironment()
	env.SetWorkerOptions(worker.Options{
		DeadlockDetectionTimeout: temporaltest.Limit,
		Interceptors:             []interceptor.WorkerInterceptor{NewActivityLogger(zap.New(core), 0)},
	})
	env.SetTestTimeout(temporaltest.Limit)
	env.RegisterWorkflow(demoWorkflow)
	env.RegisterActivity(demoActivity)
	env.ExecuteWorkflow(demoWorkflow)
	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
	var seen string
	require.NoError(t, env.GetWorkflowResult(&seen))
	return seen, logs
}

func TestTraceReachesActivityAndIsLogged(t *testing.T) {
	const tid = "4bf92f3577b34da6a3ce929d0e0e4736"
	p, err := converter.GetDefaultDataConverter().ToPayload("00-" + tid + "-00f067aa0ba902b7-01")
	require.NoError(t, err)
	seen, logs := runDemo(t, &commonpb.Header{Fields: map[string]*commonpb.Payload{headerKey: p}})

	assert.Equal(t, tid, seen)
	require.Equal(t, 1, logs.Len())
	e := logs.All()[0]
	m := e.ContextMap()
	assert.Equal(t, "activity done", e.Message)
	assert.Equal(t, tid, m["trace_id"])
	assert.Equal(t, "demoActivity", m["activity"])
	assert.NotEmpty(t, m["workflow_id"])
	assert.NotEmpty(t, m["run_id"])
	assert.EqualValues(t, 1, m["attempt"])
}

func TestStartWithoutTraceDerivesOneFromTheRun(t *testing.T) {
	seen, logs := runDemo(t, nil)
	assert.Len(t, seen, 32)
	assert.Equal(t, seen, logs.All()[0].ContextMap()["trace_id"])
}

// Two activities of one run must share the id, and the id must be the same on
// every call with the same run (replay, retry).
func TestDerivedIsStablePerRun(t *testing.T) {
	a := logctx.TraceID(logctx.Derived(context.Background(), "wf-DEMO-1/run-1"))
	b := logctx.TraceID(logctx.Derived(context.Background(), "wf-DEMO-1/run-1"))
	c := logctx.TraceID(logctx.Derived(context.Background(), "wf-DEMO-1/run-2"))
	assert.Equal(t, a, b)
	assert.NotEqual(t, a, c)
}
