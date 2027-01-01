package temporaltrace

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/outcall"
)

// DefaultSlowActivity is the duration after which a finished activity is
// logged as slow when the interceptor is built with no explicit limit.
const DefaultSlowActivity = 10 * time.Second

// ActivityLogger is a worker interceptor. For every activity it puts
// workflow_id, run_id, activity and attempt into the context (so
// logctx.L(ctx, log) inside the activity carries them) and writes one line
// when the activity ends: its duration and error, at warn when it failed or
// ran slow. Pass it in worker.Options.Interceptors.
type ActivityLogger struct {
	interceptor.WorkerInterceptorBase
	log  *zap.Logger
	slow time.Duration
}

// NewActivityLogger returns the interceptor. slow <= 0 means
// DefaultSlowActivity.
func NewActivityLogger(log *zap.Logger, slow time.Duration) *ActivityLogger {
	if slow <= 0 {
		slow = DefaultSlowActivity
	}
	return &ActivityLogger{log: log, slow: slow}
}

// InterceptActivity wraps the next interceptor of the chain.
func (a *ActivityLogger) InterceptActivity(
	ctx context.Context, next interceptor.ActivityInboundInterceptor,
) interceptor.ActivityInboundInterceptor {
	return &activityInbound{ActivityInboundInterceptorBase: interceptor.ActivityInboundInterceptorBase{Next: next}, owner: a}
}

type activityInbound struct {
	interceptor.ActivityInboundInterceptorBase
	owner *ActivityLogger
}

// ExecuteActivity times the activity and logs its end.
func (i *activityInbound) ExecuteActivity(
	ctx context.Context, in *interceptor.ExecuteActivityInput,
) (any, error) {
	info := activity.GetInfo(ctx)
	// No propagated trace: derive one from the run so the workflow's activities,
	// retries included, share a trace_id.
	ctx = logctx.Derived(ctx, info.WorkflowExecution.ID+"/"+info.WorkflowExecution.RunID)
	ctx = logctx.WithFields(ctx,
		zap.String("workflow_id", info.WorkflowExecution.ID),
		zap.String("run_id", info.WorkflowExecution.RunID),
		zap.String("activity", info.ActivityType.Name),
		zap.Int32("attempt", info.Attempt),
	)
	start := time.Now()
	out, err := i.Next.ExecuteActivity(ctx, in)
	took := time.Since(start)

	log := logctx.L(ctx, i.owner.log)
	switch {
	case err != nil:
		log.Warn("activity failed", zap.Duration("took", took), zap.String("error_kind", outcall.ErrKind(err)))
	case took > i.owner.slow:
		log.Warn("slow activity", zap.Duration("took", took), zap.Duration("limit", i.owner.slow))
	default:
		log.Info("activity done", zap.Duration("took", took))
	}
	return out, err
}

// WorkerInterceptors returns the value for worker.Options.Interceptors.
func WorkerInterceptors(log *zap.Logger) []interceptor.WorkerInterceptor {
	return []interceptor.WorkerInterceptor{NewActivityLogger(log, 0)}
}
