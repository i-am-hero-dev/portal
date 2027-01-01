// Package service — last_seen.go provides GetLastSeen for reading user activity timestamps.
// Reads Redis first (debounced value from lastSeen middleware), falls back to MongoDB.
package service

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"iamhero.dev/pkg/logctx"
)

// lastSeenKeyPrefix must match the prefix in auth/middleware/last_seen.go.
const lastSeenKeyPrefix = "lastSeen:"

// GetLastSeen returns the user's last activity timestamp. Reads Redis first
// (debounced value), falls back to MongoDB user.LastSeenAt. Returns nil if
// the user has never been tracked — callers should fallback to CreatedAt.
func (s *Service) GetLastSeen(ctx context.Context, userID string) (*time.Time, error) {
	// Try Redis first — this has the most recent debounced value.
	key := lastSeenKeyPrefix + userID
	val, err := s.rdb.Get(ctx, key).Result()
	if err == nil {
		ts, parseErr := time.Parse(time.RFC3339, val)
		if parseErr == nil {
			return &ts, nil
		}
		logctx.L(ctx, s.log).Debug("failed to parse redis lastSeen timestamp",
			zap.String("userID", userID),
			zap.Error(parseErr),
		)
	} else if err != redis.Nil {
		logctx.L(ctx, s.log).Debug("redis lastSeen read failed, falling back to MongoDB",
			zap.String("userID", userID),
			zap.Error(err),
		)
	}

	// Fall back to MongoDB.
	user, findErr := s.storage.FindByID(ctx, userID)
	if findErr != nil {
		return nil, findErr
	}

	return user.LastSeenAt, nil
}
