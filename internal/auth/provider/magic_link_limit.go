package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"iamhero.dev/internal/auth"
)

// Limits of magic-link requests. The endpoint sends mail to any address, so
// without them it is a mail bomb against a third party and a way to flood our
// SMTP quota. They are per (IP, address), per address (many IPs against one
// victim) and per IP (one client walking a list of addresses).
const (
	mlLimitPairN   = 3 // per IP+address per window
	mlLimitEmailN  = 5 // per address per window
	mlLimitIPN     = 20
	mlLimitWindow  = time.Hour
	mlLimitPrefix  = "magiclink_rl:"
	mlUnknownIPKey = "unknown"
)

// Allow records one magic-link request and reports whether it is within the
// limits. The caller must not send mail when it returns false. Keys are
// hashes, so neither the address nor the IP sits in Redis in clear.
func (m *MagicLink) Allow(ctx context.Context, ip, email string) (bool, error) {
	if ip == "" {
		ip = mlUnknownIPKey
	}
	eh := auth.EmailHash(email)
	checks := []struct {
		key   string
		limit int64
	}{
		{mlLimitPrefix + "pair:" + hashKey(ip+"|"+eh), mlLimitPairN},
		{mlLimitPrefix + "email:" + eh, mlLimitEmailN},
		{mlLimitPrefix + "ip:" + hashKey(ip), mlLimitIPN},
	}
	allowed := true
	// All counters are bumped even after one is exceeded: a client that keeps
	// hammering stays blocked for the whole window.
	for _, c := range checks {
		n, err := m.rdb.Incr(ctx, c.key).Result()
		if err != nil {
			return false, fmt.Errorf("magic link rate counter: %w", err)
		}
		if n == 1 {
			if err := m.rdb.Expire(ctx, c.key, mlLimitWindow).Err(); err != nil {
				return false, fmt.Errorf("magic link rate expiry: %w", err)
			}
		}
		if n > c.limit {
			allowed = false
		}
	}
	return allowed, nil
}

func hashKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}
