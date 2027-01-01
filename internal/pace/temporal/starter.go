package temporal

import (
	"context"
	"fmt"
	"time"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// startWait is how long the answer to a marker may wait for Temporal.
const startWait = 5 * time.Second

// Starter asks for a count of a tenant's projects.
type Starter struct {
	tc    client.Client
	queue string
}

// NewStarter starts workflows on the waiter's main task queue.
func NewStarter(tc client.Client, queue string) *Starter { return &Starter{tc: tc, queue: queue} }

// Start starts the tenant's count, or makes the running one count once more.
func (s *Starter) Start(ctx context.Context, tenantID string) error {
	_, err := s.tc.SignalWithStartWorkflow(ctx, WorkflowID(tenantID), againSignal, nil,
		client.StartWorkflowOptions{TaskQueue: s.queue}, WorkflowName, Input{TenantID: tenantID})
	if err != nil {
		return fmt.Errorf("start the pace count: %w", err)
	}
	return nil
}

// AfterMarker is Start for the tenant in ctx, after a marker of its production was stored.
// The marker is good without it, so a start that fails is only logged: the daily count
// makes up for it.
func (s *Starter) AfterMarker(log *zap.Logger) func(ctx context.Context) {
	return func(ctx context.Context) {
		sctx, cancel := context.WithTimeout(logctx.Detach(ctx), startWait) // also when the sender has gone
		defer cancel()
		if err := s.Start(sctx, tenant.Get(ctx)); err != nil {
			logctx.L(ctx, log).Warn("pace: count not started after a marker", zap.Error(err))
		}
	}
}
