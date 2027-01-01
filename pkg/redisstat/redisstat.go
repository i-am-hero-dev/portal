// Package redisstat counts the Redis calls one request ran and the time they
// took, the way pkg/mg does it for MongoDB: a slow request in the access log
// then says which of the two it waited for.
package redisstat

import (
	"context"
	"net"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// Stats is what one request spent in Redis. Atomic because a handler may
// call Redis from several goroutines.
type Stats struct {
	ops     atomic.Int64
	nanos   atomic.Int64
	slowest atomic.Pointer[Call]
}

// Call is one Redis call as the log names it.
type Call struct {
	// Command is the command name, for a pipeline the names of its commands.
	// Never a key or a value: those can hold tokens.
	Command string
	Time    time.Duration
	// NewConn is true when the call signed in a new connection, so its time
	// holds that and usually the dial. A call whose dial failed or was not
	// waited out has false: the client dials outside the call's context.
	NewConn bool
}

// Ops is the number of calls; a pipeline is one call.
func (s *Stats) Ops() int64 { return s.ops.Load() }

// Time is the summed time of the calls, waiting for a connection included.
func (s *Stats) Time() time.Duration { return time.Duration(s.nanos.Load()) }

// Slowest is the longest call; ok is false when there was none.
func (s *Stats) Slowest() (c Call, ok bool) {
	if p := s.slowest.Load(); p != nil {
		return *p, true
	}
	return Call{}, false
}

func (s *Stats) add(c Call) {
	s.ops.Add(1)
	s.nanos.Add(int64(c.Time))
	for {
		old := s.slowest.Load()
		if old != nil && old.Time >= c.Time {
			return
		}
		if kept := c; s.slowest.CompareAndSwap(old, &kept) {
			return
		}
	}
}

type ctxKey struct{}

// callKey marks the context inside a call; its value is the call's *atomic.Bool
// "a connection was opened".
type callKey struct{}

// With returns a context whose Redis calls are counted in the returned Stats.
func With(ctx context.Context) (context.Context, *Stats) {
	s := &Stats{}
	return context.WithValue(ctx, ctxKey{}, s), s
}

// Carry shares src's counter with dst, for a handler that runs on a context
// of its own.
func Carry(dst, src context.Context) context.Context {
	if s, ok := src.Value(ctxKey{}).(*Stats); ok {
		return context.WithValue(dst, ctxKey{}, s)
	}
	return dst
}

// Hook is the go-redis hook that does the counting: client.AddHook(Hook{}).
type Hook struct{}

var _ redis.Hook = Hook{}

// DialHook leaves dialing as it is: its time is part of the waiting call.
func (Hook) DialHook(next redis.DialHook) redis.DialHook {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		return next(ctx, network, addr)
	}
}

// ProcessHook counts a single command.
func (Hook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		ctx, done := begin(ctx, cmd)
		defer done()
		return next(ctx, cmd)
	}
}

// ProcessPipelineHook counts a pipeline or a transaction as one call.
func (Hook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return func(ctx context.Context, cmds []redis.Cmder) error {
		ctx, done := begin(ctx, cmds...)
		defer done()
		return next(ctx, cmds)
	}
}

// begin starts the clock of one call. Opening a connection signs in through
// the same hooks: such an inner call is not counted, its time is already in
// the outer one, it only marks that one as having opened a connection.
func begin(ctx context.Context, cmds ...redis.Cmder) (inner context.Context, done func()) {
	if opened, ok := ctx.Value(callKey{}).(*atomic.Bool); ok {
		opened.Store(true)
		return ctx, func() {}
	}
	s, ok := ctx.Value(ctxKey{}).(*Stats)
	if !ok {
		return ctx, func() {}
	}
	opened, start := &atomic.Bool{}, time.Now()
	return context.WithValue(ctx, callKey{}, opened), func() {
		took := time.Since(start)
		s.add(Call{Command: names(cmds), Time: took, NewConn: opened.Load()})
	}
}

// maxNames keeps the log line short when a pipeline mixes many commands.
const maxNames = 8

// names lists the different command names in the order they were sent.
func names(cmds []redis.Cmder) string {
	var out []string
	for _, c := range cmds {
		if c == nil || slices.Contains(out, c.Name()) {
			continue
		}
		if len(out) == maxNames {
			return strings.Join(out, " ") + " …"
		}
		out = append(out, c.Name())
	}
	return strings.Join(out, " ")
}
