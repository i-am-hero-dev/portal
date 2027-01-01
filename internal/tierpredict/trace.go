package tierpredict

import (
	"context"
	"strings"
	"time"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// slowTotal is how long after the task's creation a finished prediction is
// still ordinary; past it the final line is a warning.
const slowTotal = 5 * time.Second

// Triggers say why a prediction ran; they are a field of every log line of it.
const (
	TriggerCreate       = "create"
	TriggerEdit         = "edit"
	TriggerPredictAgain = "predict-again"
	TriggerSettle       = "settle"
	TriggerRetry        = "retry"
)

type traceKey struct{}

// trace holds what the totals need: when the task was created. The keys every
// line carries live in the context's correlation fields (package logctx).
type trace struct {
	created time.Time // when the task was created: totals are counted from it
}

// withTrace adds the keys of this run (task key and id, gen, trigger) to the
// correlation fields of ctx. The Temporal activity interceptor has already put
// trace_id, workflow_id, run_id, activity and attempt there, so one grep on the
// task key, the gen or the trace id tells the whole story of a prediction.
func withTrace(ctx context.Context, t *taskmodel.Task, gen, trigger string) context.Context {
	ctx = logctx.WithFields(ctx,
		zap.String("task", t.Key), zap.String("task_id", t.ID.Hex()), zap.String("gen", gen), zap.String("trigger", trigger))
	return context.WithValue(ctx, traceKey{}, &trace{created: t.CreatedAt})
}

// tlog returns base with the correlation fields of ctx attached.
func tlog(ctx context.Context, base *zap.Logger) *zap.Logger { return logctx.L(ctx, base) }

// sinceCreate is the time from the task's creation to now, as a log field.
func sinceCreate(ctx context.Context) zap.Field {
	if tr, ok := ctx.Value(traceKey{}).(*trace); ok && !tr.created.IsZero() {
		return zap.Int64("since_create_ms", utc.Now().Sub(tr.created).Milliseconds())
	}
	return zap.Skip()
}

// elapsedSinceCreate is the same time as a duration, 0 when unknown.
func elapsedSinceCreate(ctx context.Context) time.Duration {
	if tr, ok := ctx.Value(traceKey{}).(*trace); ok && !tr.created.IsZero() {
		return utc.Now().Sub(tr.created)
	}
	return 0
}

// partNames lists the tiers of a split's parts for a log line.
func partNames(parts []Part) string {
	names := make([]string, 0, len(parts))
	for _, p := range parts {
		names = append(names, p.Tier)
	}
	return strings.Join(names, ",")
}
