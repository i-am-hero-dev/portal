// Package event provides domain event publishing and subscribing contracts.
// This file implements a Watermill Redis Streams subscriber.
package event

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill-redisstream/pkg/redisstream"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
)

var _ Subscriber = (*WatermillSubscriber)(nil)

// WatermillSubscriber subscribes to domain events from Redis Streams via Watermill.
// Each subscriber uses a consumer group so that messages are delivered at-least-once
// and not duplicated across multiple instances of the same subscriber.
type WatermillSubscriber struct {
	sub           *redisstream.Subscriber
	consumerGroup string
	log           *zap.Logger
}

// NewWatermillSubscriber creates a subscriber backed by Redis Streams.
// consumerGroup identifies this subscriber — messages are distributed within a group
// so only one instance processes each message.
func NewWatermillSubscriber(redisClient redis.UniversalClient, consumerGroup string, logger *zap.Logger) (*WatermillSubscriber, error) {
	if redisClient == nil {
		return nil, fmt.Errorf("redis client is required")
	}
	if consumerGroup == "" {
		return nil, fmt.Errorf("consumer group is required")
	}
	if logger == nil {
		logger = zap.NewNop()
	}

	sub, err := redisstream.NewSubscriber(redisstream.SubscriberConfig{
		Client:        borrowedClient{redisClient}, // closing the subscriber must not close the shared client
		ConsumerGroup: consumerGroup,
	}, watermill.NopLogger{})
	if err != nil {
		return nil, fmt.Errorf("create watermill subscriber: %w", err)
	}

	return &WatermillSubscriber{
		sub:           sub,
		consumerGroup: consumerGroup,
		log:           logger.Named("watermill-subscriber"),
	}, nil
}

// Subscribe starts consuming messages from the given topic and dispatches them
// to the handler. This method blocks until the context is cancelled.
func (s *WatermillSubscriber) Subscribe(ctx context.Context, topic string, handler func(event *model.Event) error) error {
	messages, err := s.sub.Subscribe(ctx, topic)
	if err != nil {
		return fmt.Errorf("subscribe to %s: %w", topic, err)
	}

	s.log.Info("subscribed to topic",
		zap.String("topic", topic),
		zap.String("consumerGroup", s.consumerGroup),
	)

	for msg := range messages {
		var evt model.Event
		if err := json.Unmarshal(msg.Payload, &evt); err != nil {
			s.log.Error("unmarshal event from topic, skipping",
				zap.String("topic", topic),
				zap.Error(err),
			)
			// Ack malformed messages — they will never succeed on retry
			// and Nack causes infinite redelivery loops.
			msg.Ack()
			continue
		}

		if err := handler(&evt); err != nil {
			s.log.Error("handle event from topic, skipping",
				zap.String("topic", topic),
				zap.String("eventID", evt.EventID),
				zap.String("tenantID", evt.TenantID),
				zap.Error(err),
			)
			// Ack failed messages — handler errors (validation, missing fields)
			// are permanent and Nack causes infinite redelivery loops that
			// fill logs and waste resources.
			msg.Ack()
			continue
		}

		msg.Ack()
	}

	return nil
}

// Close closes the underlying Watermill subscriber.
func (s *WatermillSubscriber) Close() error {
	return s.sub.Close()
}
