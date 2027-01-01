package migrations

import (
	"context"
	"fmt"

	"github.com/redis/go-redis/v9"

	"iamhero.dev/internal/seed"
)

// RedisKeyPatterns returns a migration that validates Redis connectivity.
// Redis is schemaless, so this migration verifies the connection and documents
// expected key patterns via comments.
//
// Expected key patterns:
//   - session:{sessionID}     — user sessions (auth domain)
//   - cache:kg:{query_hash}   — knowledge graph query cache
//   - event:{stream}          — Watermill event streams
func RedisKeyPatterns(client *redis.Client) seed.Migration {
	return seed.Migration{
		Version:     6,
		Description: "validate redis connectivity and key patterns",
		Database:    "redis",
		Up: func(ctx context.Context) error {
			if err := client.Ping(ctx).Err(); err != nil {
				return fmt.Errorf("redis ping: %w", err)
			}
			return nil
		},
	}
}
