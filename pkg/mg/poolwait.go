package mg

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/event"
	"go.uber.org/zap"
)

// slowCheckout is how long an operation may wait for a connection before it
// is logged.
const slowCheckout = 20 * time.Millisecond

// poolMonitor logs operations that waited for a connection: none was free, or
// a new one had to be opened and signed in. OpStats cannot show it, a
// command's time starts when it has a connection. The driver does not say
// whose operation it was, so the line is matched to a request by its time.
func poolMonitor(log *zap.Logger) *event.PoolMonitor {
	return &event.PoolMonitor{Event: func(e *event.PoolEvent) {
		switch {
		case e.Type == event.ConnectionCheckedOut && e.Duration > slowCheckout:
			log.Warn("slow mongodb connection checkout", zap.Duration("waited", e.Duration))
		case e.Type == event.ConnectionCheckOutFailed && e.Reason != event.ReasonPoolClosed && !errors.Is(e.Error, context.Canceled):
			log.Warn("no mongodb connection", zap.Duration("waited", e.Duration), zap.String("reason", e.Reason))
		}
	}}
}

// serverMonitor logs a lost MongoDB server: operations then wait for it to
// come back before they even ask for a connection.
func serverMonitor(log *zap.Logger) *event.ServerMonitor {
	return &event.ServerMonitor{ServerHeartbeatFailed: func(e *event.ServerHeartbeatFailedEvent) {
		log.Warn("mongodb heartbeat failed", zap.Duration("after", e.Duration), zap.Error(e.Failure))
	}}
}
