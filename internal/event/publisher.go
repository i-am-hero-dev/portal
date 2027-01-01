// Package event provides domain event publishing and subscribing contracts.
// This file implements a real event publisher backed by Watermill + Redis Streams.
package event

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill-redisstream/pkg/redisstream"
	wmMessage "github.com/ThreeDotsLabs/watermill/message"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/answerby"
	"iamhero.dev/pkg/logctx"
)

var _ Publisher = (*WatermillPublisher)(nil)

// WatermillPublisher publishes domain events to Redis Streams via Watermill.
// The event's EventType is used as the Watermill topic (e.g. "kg.sync.started").
type WatermillPublisher struct {
	pub *redisstream.Publisher
	log *zap.Logger
}

// streamCap is the most events a stream keeps: uncapped, they filled Redis and no write went in.
const streamCap = 2000

// NewWatermillPublisher creates a publisher backed by Redis Streams.
// The redisClient should be an already-connected go-redis client.
func NewWatermillPublisher(redisClient redis.UniversalClient, logger *zap.Logger) (*WatermillPublisher, error) {
	if redisClient == nil {
		return nil, fmt.Errorf("redis client is required")
	}

	if logger == nil {
		logger = zap.NewNop()
	}

	pub, err := redisstream.NewPublisher(redisstream.PublisherConfig{
		Client:        borrowedClient{redisClient}, // closing the publisher must not close the shared client
		DefaultMaxlen: streamCap,
	}, watermill.NopLogger{})
	if err != nil {
		return nil, fmt.Errorf("create watermill publisher: %w", err)
	}

	return &WatermillPublisher{
		pub: pub,
		log: logger.Named("watermill-publisher"),
	}, nil
}

// Publish serializes the event envelope to JSON and publishes it to the
// Redis Stream topic matching the event's EventType.
func (p *WatermillPublisher) Publish(ctx context.Context, evt *model.Event) error {
	payload, err := json.Marshal(evt)
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}

	msg := wmMessage.NewMessage(evt.EventID, payload)
	// The request's values (its Redis counter), not its cancellation: an event
	// of a finished change is published even when the caller hangs up.
	msg.SetContext(answerby.PastRequest(ctx))

	if err := p.pub.Publish(evt.EventType, msg); err != nil {
		return fmt.Errorf("publish to %s: %w", evt.EventType, err)
	}

	logctx.L(ctx, p.log).Debug("event published",
		zap.String("eventID", evt.EventID),
		zap.String("eventType", evt.EventType),
		zap.String("tenantID", evt.TenantID),
	)

	return nil
}

// Close closes the underlying Watermill publisher.
func (p *WatermillPublisher) Close() error {
	return p.pub.Close()
}
