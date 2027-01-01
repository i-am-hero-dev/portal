// Package event provides domain event publishing and subscribing contracts.
package event

import (
	"context"

	"iamhero.dev/internal/event/model"
)

// Publisher publishes domain events. Implementations that hold resources
// (e.g. Redis connections) must release them in Close().
type Publisher interface {
	Publish(ctx context.Context, event *model.Event) error
	Close() error
}

// Subscriber subscribes to domain events by topic. Implementations that hold
// resources (e.g. Redis connections) must release them in Close().
type Subscriber interface {
	Subscribe(ctx context.Context, topic string, handler func(event *model.Event) error) error
	Close() error
}
