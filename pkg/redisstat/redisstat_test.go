package redisstat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHook_CountsTheCallsOfItsContext(t *testing.T) {
	ctx, stats := With(context.Background())
	boom := errors.New("boom")
	one := Hook{}.ProcessHook(func(context.Context, redis.Cmder) error {
		time.Sleep(3 * time.Millisecond)
		return boom
	})
	nested := Hook{}.ProcessHook(func(ctx context.Context, c redis.Cmder) error { return one(ctx, c) })
	many := Hook{}.ProcessPipelineHook(func(context.Context, []redis.Cmder) error { return nil })

	assert.ErrorIs(t, one(ctx, nil), boom, "a failed call counts and keeps its error")
	assert.ErrorIs(t, nested(ctx, nil), boom, "the sign-in of a new connection is part of the call that waited")
	assert.NoError(t, many(Carry(context.Background(), ctx), nil), "a carried context counts too")
	assert.NoError(t, many(context.Background(), nil), "another request's call does not")

	assert.Equal(t, int64(3), stats.Ops())
	assert.GreaterOrEqual(t, stats.Time(), 3*time.Millisecond)
}

func TestHook_RemembersTheSlowestCallByNameOnly(t *testing.T) {
	ctx, stats := With(context.Background())
	_, ok := stats.Slowest()
	assert.False(t, ok, "no call yet")

	wait := func(d time.Duration) redis.ProcessHook {
		return Hook{}.ProcessHook(func(context.Context, redis.Cmder) error { time.Sleep(d); return nil })
	}
	bg := context.Background()
	get := redis.NewStringCmd(bg, "GET", "session:secret")
	assert.NoError(t, wait(0)(ctx, get))
	signIn := wait(0)
	tx := Hook{}.ProcessPipelineHook(func(ctx context.Context, _ []redis.Cmder) error {
		time.Sleep(20 * time.Millisecond)
		return signIn(ctx, redis.NewStatusCmd(bg, "hello", "3", "auth", "secret"))
	})
	assert.NoError(t, tx(ctx, []redis.Cmder{
		redis.NewStatusCmd(bg, "multi"), redis.NewIntCmd(bg, "incr", "secret"),
		redis.NewIntCmd(bg, "incr", "secret2"), redis.NewSliceCmd(bg, "exec"),
	}))
	assert.NoError(t, wait(0)(ctx, get), "a later quick call does not replace it")

	slow, ok := stats.Slowest()
	assert.True(t, ok)
	assert.Equal(t, "multi incr exec", slow.Command, "each name once, no key, no value")
	assert.GreaterOrEqual(t, slow.Time, 20*time.Millisecond)
	assert.True(t, slow.NewConn, "the sign-in inside it means it opened a connection")
	assert.Equal(t, int64(3), stats.Ops())
}

// The real client signs in through the hooks of the call that needed the
// connection; NewConn rests on that.
func TestHook_NewConnWithTheRealClient(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	rdb.AddHook(Hook{})

	for i, wantNew := range []bool{true, false} {
		ctx, stats := With(context.Background())
		_, err := rdb.TxPipelined(ctx, func(p redis.Pipeliner) error {
			p.Incr(ctx, "k")
			p.PTTL(ctx, "k")
			return nil
		})
		require.NoError(t, err)
		slow, ok := stats.Slowest()
		require.True(t, ok)
		assert.Equal(t, "multi incr pttl exec", slow.Command)
		assert.Equal(t, wantNew, slow.NewConn, "call %d", i)
		assert.Equal(t, int64(1), stats.Ops())
	}

	single := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { _ = single.Close() })
	single.AddHook(Hook{})
	ctx, stats := With(context.Background())
	require.NoError(t, single.Set(ctx, "k", "v", 0).Err())
	slow, _ := stats.Slowest()
	assert.Equal(t, "set", slow.Command)
	assert.True(t, slow.NewConn, "a single command takes another path in the client")
}

func TestNames_CutsALongPipeline(t *testing.T) {
	sent := []string{"a", "b", "c", "d", "e", "f", "g", "h", "h", "i"}
	cmds := make([]redis.Cmder, 0, len(sent))
	for _, n := range sent {
		cmds = append(cmds, redis.NewCmd(context.Background(), n))
	}
	assert.Equal(t, "a b c d e f g h …", names(cmds))
}
