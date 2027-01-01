package runnercli

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A box that is still being made can appear after a removal: it is asked until
// the client returned, and then once more.
func TestEndBox_RemovesUntilTheClientReturns(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var asked atomic.Int32
	gone := make(chan struct{})
	run := func(client context.Context) ([]byte, error) { <-gone; return nil, client.Err() }
	remove := func() error {
		if asked.Add(1) == 3 {
			close(gone)
		}
		return nil
	}
	_, err := endBox(ctx, run, remove, time.Millisecond, time.Minute)
	require.ErrorIs(t, err, context.Canceled)
	require.NotErrorIs(t, err, errBoxStays)
	require.GreaterOrEqual(t, asked.Load(), int32(4)) // a tick can come before the client's return is seen
}

func TestEndBox_KillsAClientThatNeverReturns(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	run := func(client context.Context) ([]byte, error) { <-client.Done(); return nil, client.Err() }
	_, err := endBox(ctx, run, func() error { return nil }, time.Millisecond, 10*time.Millisecond)
	require.ErrorIs(t, err, errBoxStays)
}
