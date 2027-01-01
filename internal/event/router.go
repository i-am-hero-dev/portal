// Package event provides domain event publishing and subscribing contracts.
// This file implements an event router that dispatches events to registered handlers.
package event

import (
	"context"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
)

// HandlerFunc processes a domain event. Implementations must be idempotent
// because Watermill provides at-least-once delivery.
type HandlerFunc func(ctx context.Context, event *model.Event) error

// Router dispatches domain events to registered handler functions.
// Each topic can have one handler. The router starts a goroutine per subscription.
// Handle must be called before Start — calling Handle after Start panics.
type Router struct {
	subscriber Subscriber
	handlers   map[string]HandlerFunc
	log        *zap.Logger
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	started    bool
}

// RouterConfig holds required dependencies for the event Router.
type RouterConfig struct {
	Subscriber Subscriber
	Logger     *zap.Logger
}

// Validate checks that all required dependencies are present.
func (c RouterConfig) Validate() error {
	if c.Subscriber == nil {
		return fmt.Errorf("subscriber is required")
	}
	if c.Logger == nil {
		return fmt.Errorf("logger is required")
	}
	return nil
}

// NewRouter creates a new event Router.
func NewRouter(cfg RouterConfig) (*Router, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid router config: %w", err)
	}
	return &Router{
		subscriber: cfg.Subscriber,
		handlers:   make(map[string]HandlerFunc),
		log:        cfg.Logger.Named("event-router"),
	}, nil
}

// Handle registers a handler for the given event topic.
// Must be called before Start — panics if called after Start.
func (r *Router) Handle(topic string, handler HandlerFunc) {
	if r.started {
		panic("event: Handle called after Start")
	}
	r.handlers[topic] = handler
}

// Start begins consuming events for all registered topics.
// Each topic gets its own goroutine. The provided context is used as the
// parent for all subscriptions — cancelling it will shut them down.
// Call Stop to shut down gracefully.
func (r *Router) Start(ctx context.Context) error {
	if len(r.handlers) == 0 {
		logctx.L(ctx, r.log).Info("no event handlers registered, router idle")
		return nil
	}

	r.started = true
	ctx, cancel := context.WithCancel(ctx)
	r.cancel = cancel

	for topic, handler := range r.handlers {
		r.wg.Add(1)
		go r.runSubscription(ctx, topic, handler)
	}

	logctx.L(ctx, r.log).Info("event router started", zap.Int("handlers", len(r.handlers)))
	return nil
}

// Stop gracefully shuts down all subscriptions and waits for them to finish.
func (r *Router) Stop() {
	if r.cancel != nil {
		r.cancel()
	}
	r.wg.Wait()
	r.log.Info("event router stopped")
}

// runSubscription runs a single topic subscription in a goroutine.
func (r *Router) runSubscription(ctx context.Context, topic string, handler HandlerFunc) {
	defer r.wg.Done()

	// Wrap the handler to pass ctx through.
	wrappedHandler := func(evt *model.Event) error {
		return handler(ctx, evt)
	}

	if err := r.subscriber.Subscribe(ctx, topic, wrappedHandler); err != nil {
		logctx.L(ctx, r.log).Error("subscription error",
			zap.String("topic", topic),
			zap.Error(err),
		)
	}
}
