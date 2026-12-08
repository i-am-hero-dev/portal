package provider

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	magicLinkPrefix = "magiclink:"
	magicLinkTTL    = 15 * time.Minute
)

// MagicLink implements magic link authentication via Redis token storage.
type MagicLink struct {
	rdb     *redis.Client
	baseURL string
}

// NewMagicLink creates a new MagicLink provider.
func NewMagicLink(rdb *redis.Client, baseURL string) *MagicLink {
	return &MagicLink{rdb: rdb, baseURL: baseURL}
}

func (m *MagicLink) Name() string { return "email" }

func (m *MagicLink) AuthURL(_ string) string { return "" }

func (m *MagicLink) Exchange(_ context.Context, _ string) (info *UserInfo, tokens *TokenPair, err error) {
	return nil, nil, fmt.Errorf("magic link does not support Exchange")
}

// tokenKey is the Redis key of a token. Only the SHA-256 of the token is
// stored, so a Redis dump or a MONITOR session does not hand out working
// sign-in links.
func tokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return magicLinkPrefix + hex.EncodeToString(sum[:])
}

// GenerateToken creates a magic link token and stores it in Redis.
func (m *MagicLink) GenerateToken(ctx context.Context, email string) (string, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}

	token := hex.EncodeToString(tokenBytes)

	if err := m.rdb.Set(ctx, tokenKey(token), email, magicLinkTTL).Err(); err != nil {
		return "", fmt.Errorf("store magic link: %w", err)
	}

	return token, nil
}

// ValidateToken consumes a magic link token and returns the associated email.
// GETDEL reads and deletes in one atomic step, so two concurrent requests with
// the same link cannot both succeed (a GET followed by a DEL could).
func (m *MagicLink) ValidateToken(ctx context.Context, token string) (string, error) {
	email, err := m.rdb.GetDel(ctx, tokenKey(token)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", fmt.Errorf("invalid or expired token")
		}
		return "", fmt.Errorf("read magic link: %w", err)
	}
	return email, nil
}

// LinkURL returns the full magic link URL for a given token.
func (m *MagicLink) LinkURL(token string) string {
	return m.baseURL + "/auth/magic-link/verify?token=" + token
}
