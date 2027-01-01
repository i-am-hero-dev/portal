package logctxtest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// recorder counts the failures instead of failing.
type recorder struct {
	testing.TB
	failed int
}

func (r *recorder) Helper()               {}
func (r *recorder) Errorf(string, ...any) { r.failed++ }

func TestLogger_FailsOnlyWithoutTrace(t *testing.T) {
	r := &recorder{TB: t}
	log := Logger(r)
	ctx := logctx.New(context.Background())

	logctx.L(ctx, log).Info("traced")
	logctx.L(ctx, log).With(zap.String("k", "v")).Warn("traced")
	log.Info("traced by hand", zap.String("trace_id", logctx.TraceID(ctx)))
	assert.Zero(t, r.failed)

	log.Info("plain")
	logctx.L(context.Background(), log).Debug("no trace in ctx")
	assert.Equal(t, 2, r.failed)
}
