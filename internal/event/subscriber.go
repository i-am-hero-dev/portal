// Package event provides domain event publishing and subscribing contracts.
// This file implements a Watermill Redis Streams subscriber.
package event

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"github.com/ThreeDotsLabs/watermill"
	"github.com/ThreeDotsLabs/watermill-redisstream/pkg/redisstream"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
)

var _ Subscriber = (*WatermillSubscriber)(nil)

// WatermillSubscriber subscribes to domain events from Redis Streams via Watermill.
// With a consumer group (NewWatermillSubscriber) messages are delivered at-least-once
// and not duplicated across multiple instances of the same subscriber; without one
// (NewBroadcastSubscriber) every instance gets every message.
type WatermillSubscriber struct {
	sub           *redisstream.Subscriber
	consumerGroup string
	log           *zap.Logger

	// Watermill's Close must not meet a Subscribe that is starting: Close waits for starts.
	starting sync.RWMutex
	closing  context.Context //nolint:containedctx // ends the starts that Close waits for
	stop     context.CancelFunc
}

// NewWatermillSubscriber creates a subscriber backed by Redis Streams.
// consumerGroup identifies this subscriber — messages are distributed within a group
// so only one instance processes each message.
func NewWatermillSubscriber(redisClient redis.UniversalClient, consumerGroup string, logger *zap.Logger) (*WatermillSubscriber, error) {
	if consumerGroup == "" {
		return nil, fmt.Errorf("consumer group is required")
	}
	return newSubscriber(redisClient, consumerGroup, "", logger)
}

// NewSubscriberFromNow is NewWatermillSubscriber for a group that, on its very
// first start, skips what the streams hold already. Later starts go on where the
// group stopped.
func NewSubscriberFromNow(redisClient redis.UniversalClient, consumerGroup string, logger *zap.Logger) (*WatermillSubscriber, error) {
	if consumerGroup == "" {
		return nil, fmt.Errorf("consumer group is required")
	}
	return newSubscriber(redisClient, consumerGroup, "$", logger)
}

// NewBroadcastSubscriber creates a subscriber that gets every message published
// after it starts, whoever else reads the stream. It is for state each process
// holds for itself, such as its open browser streams. Nothing is stored for it in
// Redis: messages published while the process is down are not delivered later.
func NewBroadcastSubscriber(redisClient redis.UniversalClient, logger *zap.Logger) (*WatermillSubscriber, error) {
	return newSubscriber(redisClient, "", "", logger)
}

// newSubscriber builds the subscriber; Watermill reads without a group (every
// reader gets every message) when consumerGroup is empty. firstID is where a new
// group begins, empty for the oldest message.
func newSubscriber(redisClient redis.UniversalClient, consumerGroup, firstID string, logger *zap.Logger) (*WatermillSubscriber, error) {
	if redisClient == nil {
		return nil, fmt.Errorf("redis client is required")
	}
	if logger == nil {
		logger = zap.NewNop()
	}

	sub, err := redisstream.NewSubscriber(redisstream.SubscriberConfig{
		Client:        borrowedClient{redisClient}, // closing the subscriber must not close the shared client
		ConsumerGroup: consumerGroup,
		OldestId:      firstID,
	}, watermill.NopLogger{})
	if err != nil {
		return nil, fmt.Errorf("create watermill subscriber: %w", err)
	}

	closing, stop := context.WithCancel(context.Background())
	return &WatermillSubscriber{
		closing:       closing,
		stop:          stop,
		sub:           sub,
		consumerGroup: consumerGroup,
		log:           logger.Named("watermill-subscriber"),
	}, nil
}

// Subscribe starts consuming messages from the given topic and dispatches them
// to the handler. This method blocks until the context is cancelled or the subscriber
// is closed; closed before it began, it returns nil at once.
func (s *WatermillSubscriber) Subscribe(ctx context.Context, topic string, handler func(event *model.Event) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.closing, cancel)()

	s.starting.RLock()
	messages, err := s.sub.Subscribe(ctx, topic)
	s.starting.RUnlock()
	if err != nil {
		if s.closing.Err() != nil {
			logctx.L(ctx, s.log).Debug("closed while subscribing", zap.String("topic", topic), zap.Error(err))
			return nil
		}
		return fmt.Errorf("subscribe to %s: %w", topic, err)
	}

	logctx.L(ctx, s.log).Info("subscribed to topic",
		zap.String("topic", topic),
		zap.String("consumerGroup", s.consumerGroup),
	)

	for msg := range messages {
		var evt model.Event
		if err := json.Unmarshal(msg.Payload, &evt); err != nil {
			logctx.L(ctx, s.log).Error("unmarshal event from topic, skipping",
				zap.String("topic", topic),
				zap.Error(err),
			)
			// Ack malformed messages — they will never succeed on retry
			// and Nack causes infinite redelivery loops.
			msg.Ack()
			continue
		}

		if err := handler(&evt); err != nil {
			logctx.L(ctx, s.log).Error("handle event from topic, skipping",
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
	s.stop()
	s.starting.Lock()
	defer s.starting.Unlock()
	return s.sub.Close()
}
