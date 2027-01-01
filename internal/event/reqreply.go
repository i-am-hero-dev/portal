// Package event — reqreply.go implements a request-reply pattern on top of
// Watermill's pub-sub. The bridge tracks in-flight requests by correlationID
// and routes responses back to the caller via Go channels.
//
// Usage:
//  1. Hub publishes a request event (e.g. "embed.search.requested")
//  2. Waiter processes the request and publishes a response (e.g. "embed.search.completed")
//  3. Hub's event router calls bridge.HandleResponse to route it back
//  4. The original caller receives the response on a channel with a timeout
package event

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	"go.uber.org/zap"

	"iamhero.dev/internal/event/model"
	"iamhero.dev/pkg/logctx"
)

// ReplyEnvelope wraps a response payload with routing metadata.
// The CorrelationID must match the original request's Meta.CorrelationID.
type ReplyEnvelope struct {
	CorrelationID string          `json:"correlationID"`
	Data          json.RawMessage `json:"data"`
	Error         string          `json:"error,omitempty"`
}

// RequestReplyBridge manages pending request-reply exchanges.
// It is safe for concurrent use.
type RequestReplyBridge struct {
	pending sync.Map // correlationID → chan *ReplyEnvelope
	pub     Publisher
	log     *zap.Logger
}

// NewRequestReplyBridge creates a bridge for coordinating request-reply over pub-sub.
func NewRequestReplyBridge(pub Publisher, log *zap.Logger) *RequestReplyBridge {
	return &RequestReplyBridge{
		pub: pub,
		log: log.Named("reqreply"),
	}
}

// Request publishes a request event and waits for a matching response.
// The context deadline controls the timeout. Returns the reply envelope
// or an error if the context expires before a response arrives.
func (b *RequestReplyBridge) Request(ctx context.Context, evt *model.Event) (*ReplyEnvelope, error) {
	ch := make(chan *ReplyEnvelope, 1)
	correlationID := evt.Meta.CorrelationID

	b.pending.Store(correlationID, ch)
	defer b.pending.Delete(correlationID)

	if err := b.pub.Publish(ctx, evt); err != nil {
		return nil, fmt.Errorf("publish request: %w", err)
	}

	select {
	case reply := <-ch:
		return reply, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("request %s timed out: %w", correlationID, ctx.Err())
	}
}

// HandleResponse is an event handler that routes incoming response events
// back to the original caller. Register it with the event router for the
// response topic (e.g. "embed.search.completed").
func (b *RequestReplyBridge) HandleResponse(ctx context.Context, evt *model.Event) error {
	var envelope ReplyEnvelope
	if err := json.Unmarshal(evt.Data, &envelope); err != nil {
		logctx.L(ctx, b.log).Error("unmarshal reply envelope", zap.Error(err))
		return nil // ack — malformed responses cannot be retried
	}

	val, ok := b.pending.Load(envelope.CorrelationID)
	if !ok {
		logctx.L(ctx, b.log).Debug("no pending request for reply",
			zap.String("correlationID", envelope.CorrelationID),
		)
		return nil // ack — caller already timed out
	}

	ch := val.(chan *ReplyEnvelope)
	select {
	case ch <- &envelope:
	default:
		logctx.L(ctx, b.log).Warn("reply channel full, discarding",
			zap.String("correlationID", envelope.CorrelationID),
		)
	}

	return nil
}
