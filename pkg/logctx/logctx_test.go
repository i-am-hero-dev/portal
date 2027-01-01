package logctx

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestNew_KeepsExistingTrace(t *testing.T) {
	ctx := New(context.Background())
	id := TraceID(ctx)
	require.Len(t, id, 32)
	assert.Equal(t, id, TraceID(New(ctx)))
}

func TestFromTraceparent(t *testing.T) {
	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	cases := map[string]string{
		"valid":     tp,
		"empty":     "",
		"garbage":   "not-a-header",
		"zero id":   "00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"too short": "00-4bf92f35",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			ctx := FromTraceparent(context.Background(), in)
			id := TraceID(ctx)
			require.Len(t, id, 32)
			if in == tp {
				assert.Equal(t, "4bf92f3577b34da6a3ce929d0e0e4736", id)
			}
		})
	}
}

func TestTraceparent_RoundTrip(t *testing.T) {
	a := New(context.Background())
	b := FromTraceparent(context.Background(), Traceparent(a))
	assert.Equal(t, TraceID(a), TraceID(b))
	assert.Empty(t, Traceparent(context.Background()))
}

func TestL_AddsTraceAndFields(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	ctx := WithFields(New(context.Background()), zap.String("workflow_id", "wf-DEMO-1"))
	ctx = WithFields(ctx, zap.String("activity", "Predict"))
	L(ctx, zap.New(core)).Info("hello")

	require.Equal(t, 1, logs.Len())
	m := logs.All()[0].ContextMap()
	assert.Equal(t, TraceID(ctx), m["trace_id"])
	assert.Equal(t, "wf-DEMO-1", m["workflow_id"])
	assert.Equal(t, "Predict", m["activity"])
}

func TestL_NoTraceReturnsBase(t *testing.T) {
	base := zap.NewNop()
	assert.Same(t, base, L(context.Background(), base))
}

func TestDetach_KeepsTraceNotCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(WithFields(New(context.Background()), zap.String("activity", "Predict")))
	cancel()
	out := Detach(ctx)
	require.NoError(t, out.Err())
	assert.Equal(t, Fields(ctx), Fields(out))
	assert.Empty(t, Fields(Detach(context.Background())))
}

func BenchmarkNewAndLogger(b *testing.B) {
	base := zap.NewNop()
	for i := 0; i < b.N; i++ {
		ctx := New(context.Background())
		L(ctx, base).Info("x")
	}
}
