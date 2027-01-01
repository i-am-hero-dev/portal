package mg

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestPoolMonitor_LogsOnlyLongWaits(t *testing.T) {
	core, logs := observer.New(zap.InfoLevel)
	m := poolMonitor(zap.New(core))
	m.Event(&event.PoolEvent{Type: event.ConnectionCheckedOut, Duration: time.Millisecond})
	m.Event(&event.PoolEvent{Type: event.ConnectionReady, Duration: time.Second})
	assert.Zero(t, logs.Len())

	m.Event(&event.PoolEvent{Type: event.ConnectionCheckedOut, Duration: 150 * time.Millisecond})
	m.Event(&event.PoolEvent{Type: event.ConnectionCheckOutFailed, Reason: "timeout"})
	m.Event(&event.PoolEvent{Type: event.ConnectionCheckOutFailed, Reason: event.ReasonTimedOut, Error: context.Canceled})
	m.Event(&event.PoolEvent{Type: event.ConnectionCheckOutFailed, Reason: event.ReasonPoolClosed})
	assert.Equal(t, 2, logs.Len(), "a caller that hung up and a closing pool are not problems")
	assert.Equal(t, "slow mongodb connection checkout", logs.All()[0].Message)
	assert.Equal(t, 150*time.Millisecond, logs.All()[0].ContextMap()["waited"])
	assert.Equal(t, "no mongodb connection", logs.All()[1].Message)
}
