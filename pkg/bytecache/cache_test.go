package bytecache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRead_EvictsLeastRecentlyUsedAndSkipsOversize(t *testing.T) {
	ctx := context.Background()
	cache := New(6)
	loads := map[string]int{}
	read := func(key, value string) {
		t.Helper()
		data, err := cache.Read(ctx, key, func(context.Context) ([]byte, error) {
			loads[key]++
			return []byte(value), nil
		})
		require.NoError(t, err)
		require.Equal(t, value, string(data))
	}
	read("a", "aaa")
	read("b", "bbb")
	read("a", "aaa")
	read("c", "ccc")
	read("a", "aaa")
	read("b", "bbb")
	read("large", "0123456")
	read("large", "0123456")
	require.Equal(t, map[string]int{"a": 1, "b": 2, "c": 1, "large": 2}, loads)
}

func TestRead_SharesOneLoadAmongConcurrentReaders(t *testing.T) {
	cache := New(64)
	var loads atomic.Int32
	started, finish := make(chan struct{}), make(chan struct{})
	var readers sync.WaitGroup
	for range 12 {
		readers.Go(func() {
			data, err := cache.Read(context.Background(), "page", func(context.Context) ([]byte, error) {
				if loads.Add(1) == 1 {
					close(started)
				}
				<-finish
				return []byte("page bytes"), nil
			})
			if err != nil || string(data) != "page bytes" {
				t.Errorf("read got %q, %v", data, err)
			}
		})
	}
	<-started
	close(finish)
	readers.Wait()
	require.EqualValues(t, 1, loads.Load())
}
