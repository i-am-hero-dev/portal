// Package middleware — last_seen.go provides debounced LastSeenAt tracking.
// Runs on all authenticated routes. Uses a Redis key with 5-minute TTL to
// avoid writing to MongoDB on every request: if the key exists, the write
// is skipped; otherwise, the key is set and MongoDB is updated.
package middleware

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/internal/auth"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// lastSeenTTL controls the debounce interval: MongoDB writes happen at most
// once per TTL period per user.
const lastSeenTTL = 5 * time.Minute

// lastSeenKeyPrefix is the Redis key prefix for debounce tracking.
const lastSeenKeyPrefix = "lastSeen:"

// LastSeen creates Fiber middleware that tracks user activity timestamps.
// It debounces writes via a Redis key with 5-minute TTL: if the key already
// exists for the user, no MongoDB write happens. This keeps write frequency
// bounded while maintaining reasonable accuracy for absence detection.
func LastSeen(rdb *redis.Client, userStorage auth.UserStorage, log *zap.Logger) fiber.Handler {
	return func(c fiber.Ctx) error {
		userID := GetUserIDFromSession(c)
		if userID == "" {
			return c.Next()
		}

		now := utc.Now()
		key := lastSeenKeyPrefix + userID

		// SetNX returns true only if the key was newly set (didn't exist).
		// This is an atomic check-and-set, avoiding race conditions.
		set, err := rdb.SetNX(c.Context(), key, now.Format(time.RFC3339), lastSeenTTL).Result() //nolint:staticcheck // SetNX is clearer for atomic check-and-set
		if err != nil {
			logctx.L(c.Context(), log).Debug("redis lastSeen debounce check failed",
				zap.String("userID", userID),
				zap.Error(err),
			)
			return c.Next()
		}

		if !set {
			// Key exists — within debounce window, skip MongoDB write.
			return c.Next()
		}

		// Key was set — persist to MongoDB in background to avoid blocking the request.
		// Detached on purpose: Fiber recycles the request context once the
		// handler returns, so it cannot be handed to a goroutine that outlives it.
		go updateLastSeen(logctx.Detach(c.Context()), userStorage, userID, now, log) //nolint:gosec // G118: request ctx is recycled by fasthttp after return

		return c.Next()
	}
}

// updateLastSeen persists the lastSeenAt timestamp to MongoDB.
// Runs in a goroutine to avoid blocking the HTTP response.
func updateLastSeen(ctx context.Context, storage auth.UserStorage, userID string, timestamp time.Time, log *zap.Logger) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if err := storage.UpdateLastSeen(ctx, userID, timestamp); err != nil {
		logctx.L(ctx, log).Warn("failed to persist lastSeenAt",
			zap.String("userID", userID),
			zap.Error(err),
		)
	}
}

// FlushLastSeenKeys scans Redis for all lastSeen:* keys and batch-persists
// them to MongoDB. Called during graceful shutdown to ensure no tracking data
// is lost (at most 5 minutes of data could be lost without this flush).
func FlushLastSeenKeys(ctx context.Context, rdb *redis.Client, userStorage auth.UserStorage, log *zap.Logger) {
	var cursor uint64
	var flushed int

	for {
		keys, nextCursor, err := rdb.Scan(ctx, cursor, lastSeenKeyPrefix+"*", 100).Result()
		if err != nil {
			logctx.L(ctx, log).Error("scan lastSeen keys failed", zap.Error(err))
			return
		}

		for _, key := range keys {
			val, getErr := rdb.Get(ctx, key).Result()
			if getErr != nil {
				logctx.L(ctx, log).Debug("flush: failed to get lastSeen key", zap.String("key", key), zap.Error(getErr))
				continue
			}
			ts, parseErr := time.Parse(time.RFC3339, val)
			if parseErr != nil {
				logctx.L(ctx, log).Debug("flush: failed to parse lastSeen timestamp", zap.String("key", key), zap.Error(parseErr))
				continue
			}
			// Extract userID from key (strip prefix).
			userID := key[len(lastSeenKeyPrefix):]
			if updateErr := userStorage.UpdateLastSeen(ctx, userID, ts); updateErr != nil {
				logctx.L(ctx, log).Warn("flush lastSeen failed",
					zap.String("userID", userID),
					zap.Error(updateErr),
				)
				continue
			}
			flushed++
		}

		cursor = nextCursor
		if cursor == 0 {
			break
		}
	}

	if flushed > 0 {
		logctx.L(ctx, log).Info("flushed lastSeen entries to MongoDB", zap.Int("count", flushed))
	}
}
