package event

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/event/model"
)

func closableSubscriber(t *testing.T, addr string) *WatermillSubscriber {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	sub, err := NewSubscriberFromNow(rdb, "group", zap.NewNop())
	require.NoError(t, err)
	return sub
}

// A hub that stops right after its start closes the subscriber while the router still
// subscribes in the background. The race detector says when the two meet.
func TestSubscriber_ClosedWhileTheRouterStarts(t *testing.T) {
	addr := miniredis.RunT(t).Addr()
	for range 20 {
		core, logs := observer.New(zap.ErrorLevel)
		sub := closableSubscriber(t, addr)
		router, err := NewRouter(RouterConfig{Subscriber: sub, Logger: zap.New(core)})
		require.NoError(t, err)
		for _, topic := range []string{"a", "b", "c"} {
			router.Handle(topic, func(context.Context, *model.Event) error { return nil })
		}
		require.NoError(t, router.Start(t.Context()))
		require.NoError(t, sub.Close())
		router.Stop()
		require.Empty(t, logs.All(), "a stop is no failed subscription")
	}
}

// A connection that does not come about must not hold the shutdown.
func TestSubscriber_CloseDoesNotWaitForAConnection(t *testing.T) {
	dialing, release := make(chan struct{}, 1), make(chan struct{})
	rdb := redis.NewClient(&redis.Options{Dialer: func(context.Context, string, string) (net.Conn, error) {
		select {
		case dialing <- struct{}{}:
		default:
		}
		<-release
		return nil, errors.New("released")
	}})
	t.Cleanup(func() { require.NoError(t, rdb.Close()) })
	t.Cleanup(func() { close(release) }) // runs first
	sub, err := NewSubscriberFromNow(rdb, "group", zap.NewNop())
	require.NoError(t, err)

	ended, closed := make(chan error, 1), make(chan error, 1)
	go func() {
		ended <- sub.Subscribe(t.Context(), "a", func(*model.Event) error { return nil })
	}()
	<-dialing
	go func() { closed <- sub.Close() }()
	for _, done := range []chan error{closed, ended} {
		select {
		case err := <-done:
			require.NoError(t, err)
		case <-time.After(20 * time.Second):
			t.Fatal("it waits for the connection")
		}
	}
}
