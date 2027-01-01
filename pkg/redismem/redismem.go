// Package redismem tells how near Redis is to its memory limit.
package redismem

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// The states of a Reading.
const (
	High    = "high" // above 80% of the limit
	OK      = "ok"   // also without a limit
	Unknown = "unknown"
)

// patience is short: GET /ready waits for the answer, and so does a deploy behind it.
const patience = 500 * time.Millisecond

// Client is the part of a Redis client that is asked.
type Client interface {
	Info(ctx context.Context, sections ...string) *redis.StringCmd
}

// Reading is what Redis said of its memory; Err tells why the state is Unknown.
type Reading struct {
	State     string
	Used, Max int64
	Err       error
}

// Read asks Redis now.
func Read(ctx context.Context, c Client) Reading {
	ctx, cancel := context.WithTimeout(ctx, patience)
	defer cancel()
	info, err := ask(ctx, c)
	if err != nil {
		return Reading{State: Unknown, Err: fmt.Errorf("ask redis for its memory: %w", err)}
	}
	used, errUsed := field(info, "used_memory")
	limit, errLimit := field(info, "maxmemory")
	if err = errors.Join(errUsed, errLimit); err != nil {
		return Reading{State: Unknown, Err: err}
	}
	r := Reading{State: OK, Used: used, Max: limit}
	if limit > 0 && float64(used) > 0.8*float64(limit) {
		r.State = High
	}
	return r
}

// ask waits no longer than ctx. The client reads its socket past the deadline of a context, up
// to its own read timeout, so the call is left behind and ends by itself.
func ask(ctx context.Context, c Client) (string, error) {
	answer := make(chan *redis.StringCmd, 1)
	go func() { answer <- c.Info(ctx, "memory") }()
	select {
	case cmd := <-answer:
		return cmd.Result()
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// field is the number of the line "name:value" of INFO.
func field(info, name string) (int64, error) {
	for line := range strings.Lines(info) {
		if value, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), name+":"); ok {
			n, err := strconv.ParseInt(value, 10, 64)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("redis says %s is %q", name, value)
			}
			return n, nil
		}
	}
	return 0, fmt.Errorf("redis says nothing of %s", name)
}
