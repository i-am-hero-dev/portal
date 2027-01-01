package mg

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
)

// OpStats counts the MongoDB commands one request ran and the time they
// took. A page that feels slow is either a few slow queries (missing index)
// or many fast ones (a query per row in a loop); the two numbers in the
// access log tell which, on production, without a profiler.
//
// Atomic because a handler may run queries from several goroutines.
type OpStats struct {
	ops   atomic.Int64
	nanos atomic.Int64

	mu      sync.Mutex
	slowest SlowOp
	trace   []ran

	// began is when the request did. Not utc.Now(): that drops the monotonic clock, and a
	// corrected wall clock would move every distance in trace.
	began time.Time
}

// SlowOp is the longest command of a request: its name and collection, such as
// "find tasks", never a filter or a value.
type SlowOp struct {
	Command string
	Time    time.Duration
}

// Slowest is the longest command finished so far; false when there was none.
func (s *OpStats) Slowest() (SlowOp, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.slowest, s.slowest.Command != ""
}

// keep remembers the command in the trace, and as the longest when it is that. The
// collection is known from the answer of a read only, so other commands have just a name.
func (s *OpStats) keep(command string, d time.Duration, reply bson.Raw) {
	end := time.Since(s.began)
	s.mu.Lock()
	defer s.mu.Unlock()
	longest := s.slowest.Command == "" || d > s.slowest.Time
	if !longest && len(s.trace) == maxTrace {
		return
	}
	if ns, ok := reply.Lookup("cursor", "ns").StringValueOK(); ok {
		if _, coll, found := strings.Cut(ns, "."); found {
			command += " " + coll
		}
	}
	if longest {
		s.slowest = SlowOp{Command: command, Time: d}
	}
	if len(s.trace) < maxTrace {
		s.trace = append(s.trace, ran{command: command, from: max(0, end-d), to: end})
	}
}

// Ops is the number of commands finished so far (getMore batches count).
func (s *OpStats) Ops() int64 { return s.ops.Load() }

// Time is the summed server round-trip time of those commands. Parallel
// queries add up, so it can exceed the request's wall time.
func (s *OpStats) Time() time.Duration { return time.Duration(s.nanos.Load()) }

type opStatsKey struct{}

// WithOpStats returns a context that collects command stats into the
// returned OpStats. The request middleware calls it once per request.
func WithOpStats(ctx context.Context) (context.Context, *OpStats) {
	s := &OpStats{began: time.Now()}
	return context.WithValue(ctx, opStatsKey{}, s), s
}

// CarryOpStats shares the request counter across a transport context boundary.
func CarryOpStats(dst, src context.Context) context.Context {
	if stats := opStatsFrom(src); stats != nil {
		return context.WithValue(dst, opStatsKey{}, stats)
	}
	return dst
}

func opStatsFrom(ctx context.Context) *OpStats {
	if ctx == nil {
		return nil
	}
	s, _ := ctx.Value(opStatsKey{}).(*OpStats)
	return s
}

// record adds one finished command to the context's stats, if any. The
// driver hands the monitor the operation's own context, so a query made
// with a request's context lands in that request's stats.
func record(ctx context.Context, command string, d time.Duration, reply bson.Raw) {
	if s := opStatsFrom(ctx); s != nil {
		s.ops.Add(1)
		s.nanos.Add(int64(d))
		s.keep(command, d, reply)
	}
}

// statsMonitor builds the command monitor. debugStarted, when not nil,
// also logs each command (the session's debug mode).
func statsMonitor(debugStarted func(context.Context, *event.CommandStartedEvent)) *event.CommandMonitor {
	return &event.CommandMonitor{
		Started: debugStarted,
		Succeeded: func(ctx context.Context, e *event.CommandSucceededEvent) {
			record(ctx, e.CommandName, e.Duration, e.Reply)
		},
		Failed: func(ctx context.Context, e *event.CommandFailedEvent) {
			record(ctx, e.CommandName, e.Duration, nil)
		},
	}
}
