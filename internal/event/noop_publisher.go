package event

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
)

var _ Publisher = (*NoopPublisher)(nil)

// NoopPublisher logs events at Debug level without publishing.
// Used as a placeholder until Watermill is wired.
type NoopPublisher struct {
	log *zap.Logger
}

// NewNoopPublisher creates a new NoopPublisher.
func NewNoopPublisher(log *zap.Logger) *NoopPublisher {
	return &NoopPublisher{log: log}
}

// Close is a no-op for the noop publisher.
func (p *NoopPublisher) Close() error { return nil }

// Publish logs the event at Debug level.
func (p *NoopPublisher) Publish(ctx context.Context, evt *model.Event) error {
	logctx.L(ctx, p.log).Debug("event published (noop)",
		zap.String("eventID", evt.EventID),
		zap.String("eventType", evt.EventType),
		zap.String("tenantID", evt.TenantID),
		zap.String("correlationID", evt.Meta.CorrelationID),
	)
	return nil
}
