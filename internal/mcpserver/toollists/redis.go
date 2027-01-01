// Package toollists remembers in Redis which tools of the MCP server each session
// has read, so that a deploy can tell the running ones to read them again.
package toollists

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

// keepFor is longer than a session lives. One that is forgotten is told once more
// than needed.
const keepFor = 30 * 24 * time.Hour

// Redis implements mcpserver.ToolLists.
type Redis struct {
	rdb redis.UniversalClient
}

// NewRedis creates the store.
func NewRedis(rdb redis.UniversalClient) *Redis { return &Redis{rdb: rdb} }

func readKey(session string) string { return "mcp:tools:read:" + session }

// Read implements mcpserver.ToolLists.
func (r *Redis) Read(ctx context.Context, session, build string) error {
	if err := r.rdb.Set(ctx, readKey(session), build, keepFor).Err(); err != nil {
		return fmt.Errorf("note the tools that a session read: %w", err)
	}
	return nil
}

// Tell implements mcpserver.ToolLists. While two hubs of different builds answer, a
// session that is told by one may read the list of the other: it is then told again
// after the given time.
func (r *Redis) Tell(ctx context.Context, session, build string, again time.Duration) (bool, error) {
	has, err := r.rdb.Get(ctx, readKey(session)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return false, fmt.Errorf("read which tools a session has: %w", err)
	}
	if has == build {
		return false, nil
	}
	first, err := r.rdb.SetNX(ctx, "mcp:tools:told:"+session+":"+build, 1, again).Result() //nolint:staticcheck // one yes for calls at the same time
	if err != nil {
		return false, fmt.Errorf("note that a session was told: %w", err)
	}
	return first, nil
}
