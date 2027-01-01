package temporaltest

import (
	"slices"

	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/workflow"
)

// older makes workflow.GetVersion answer as before the changes of Case.Before.
type older struct {
	interceptor.WorkerInterceptorBase
	r *recording
}

func (o *older) InterceptWorkflow(ctx workflow.Context, next interceptor.WorkflowInboundInterceptor) interceptor.WorkflowInboundInterceptor {
	o.r.mu.Lock()
	defer o.r.mu.Unlock()
	c := o.r.cases[workflow.GetInfo(ctx).WorkflowExecution.ID]
	if c == nil || len(c.Before) == 0 {
		return next
	}
	return &olderInbound{WorkflowInboundInterceptorBase: interceptor.WorkflowInboundInterceptorBase{Next: next}, before: c.Before}
}

type olderInbound struct {
	interceptor.WorkflowInboundInterceptorBase
	before []string
}

func (i *olderInbound) Init(out interceptor.WorkflowOutboundInterceptor) error {
	return i.Next.Init(&olderOutbound{WorkflowOutboundInterceptorBase: interceptor.WorkflowOutboundInterceptorBase{Next: out}, before: i.before})
}

type olderOutbound struct {
	interceptor.WorkflowOutboundInterceptorBase
	before []string
}

func (o *olderOutbound) GetVersion(ctx workflow.Context, change string, lowest, highest workflow.Version) workflow.Version {
	if slices.Contains(o.before, change) {
		return workflow.DefaultVersion
	}
	return o.Next.GetVersion(ctx, change, lowest, highest)
}
