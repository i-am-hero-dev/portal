// Package service implements api token management and authentication.
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// tokenPrefix marks iamhero tokens so secret scanners and humans can spot them.
const tokenPrefix = "ihr_"

// lastUsedGranularity limits lastUsedAt writes to one per token per minute.
const lastUsedGranularity = time.Minute

var _ apitoken.Service = (*Service)(nil)

// Service implements apitoken.Service.
type Service struct {
	storage apitoken.Storage
	log     *zap.Logger
	timeFn  func() time.Time
	// areaCanon maps an area name to the spelling projects already use
	// (nil = keep what was typed). Set by the hub: the token service must
	// not import the project domain.
	areaCanon func(ctx context.Context, area string) string
	// plan refuses creation past the account's plan (HERO-260); nil = no limits.
	plan entitlements.Checker
}

// SetAreaCanon sets how a token's area names are spelled: a token limited
// to "work" while projects say "Work" is limited to the same area, and the
// token stores the project spelling so the list shows the area as it is.
func (s *Service) SetAreaCanon(f func(ctx context.Context, area string) string) {
	s.areaCanon = f
}

// New creates the service. Both arguments are required.
func New(storage apitoken.Storage, log *zap.Logger) (*Service, error) {
	if storage == nil || log == nil {
		return nil, errors.New("apitoken service: storage and logger are required")
	}
	return &Service{storage: storage, log: log, timeFn: utc.DefaultTimeFn()}, nil
}

// Create validates the input, generates a random token and stores its hash.
func (s *Service) Create(ctx context.Context, in *apitoken.CreateInput) (*model.Token, string, error) {
	t, plain, err := s.build(ctx, in)
	if err != nil {
		return nil, "", err
	}
	if err := s.storage.Create(ctx, t); err != nil {
		return nil, "", err
	}
	s.log.Info("api token created", zap.String("tokenID", t.ID.Hex()), zap.Strings("scopes", t.Scopes), zap.Strings("areas", t.Areas))
	return t, plain, nil
}

// build validates in and returns the token record (not stored) and its
// plain value.
func (s *Service) build(ctx context.Context, in *apitoken.CreateInput) (*model.Token, string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, "", apitoken.ErrNameRequired
	}
	if len(name) > 100 {
		return nil, "", apitoken.ErrNameTooLong
	}
	scopes, err := normalizeScopes(in.Scopes)
	if err != nil {
		return nil, "", err
	}
	areas, err := normalizeAreas(in.Areas)
	if err != nil {
		return nil, "", err
	}
	if s.areaCanon != nil {
		for i, a := range areas {
			areas[i] = s.areaCanon(ctx, a)
		}
		areas = dedupAreas(areas)
	}
	actorType := in.ActorType
	if actorType == "" {
		actorType = string(actor.TypeUser)
	}
	if actorType != string(actor.TypeUser) && actorType != string(actor.TypeAgent) {
		return nil, "", apitoken.ErrInvalidActorType
	}
	if err = s.checkPlan(ctx, in); err != nil {
		return nil, "", err
	}
	plain, err := newPlain(tokenPrefix)
	if err != nil {
		return nil, "", err
	}
	return &model.Token{
		TenantID:  tenant.MustGet(ctx),
		UserID:    actor.Owner(ctx),
		Name:      name,
		Hash:      hashToken(plain),
		Prefix:    plain[:len(tokenPrefix)+6],
		Scopes:    scopes,
		ActorType: actorType,
		Purpose:   in.Purpose,
		Areas:     areas,
		CreatedAt: s.timeFn(),
	}, plain, nil
}

// newPlain returns prefix + 256 random bits.
func newPlain(prefix string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

// List returns the current user's tokens that are not revoked.
func (s *Service) List(ctx context.Context) ([]*model.Token, error) {
	return s.storage.FindActive(ctx)
}

// ListRevoked returns the revoked tokens; the page asks for them with ?revoked=1.
func (s *Service) ListRevoked(ctx context.Context) ([]*model.Token, error) {
	return s.storage.FindRevoked(ctx)
}

// CountRevoked counts the revoked tokens for the "revoked (N)" link.
func (s *Service) CountRevoked(ctx context.Context) (int, error) {
	return s.storage.CountRevoked(ctx)
}

// Revoke disables a token of the current user.
func (s *Service) Revoke(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return apitoken.ErrTokenNotFound
	}
	return s.storage.Revoke(ctx, oid, s.timeFn())
}

// Authenticate resolves a plain token. Any lookup failure is reported as
// ErrInvalidToken so callers cannot probe which tokens exist.
func (s *Service) Authenticate(ctx context.Context, plain string) (*model.Token, error) {
	if !strings.HasPrefix(plain, tokenPrefix) {
		return nil, apitoken.ErrInvalidToken
	}
	t, err := s.storage.FindActiveByHash(ctx, hashToken(plain))
	if err != nil {
		if !errors.Is(err, apitoken.ErrTokenNotFound) {
			s.log.Error("api token lookup failed", zap.Error(err))
		}
		return nil, apitoken.ErrInvalidToken
	}
	now := s.timeFn()
	// A run or OAuth token past its expiry is dead now, not when the TTL monitor
	// gets to it (it runs about once a minute).
	if t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) ||
		t.AccessExpiresAt != nil && !now.Before(*t.AccessExpiresAt) {
		return nil, apitoken.ErrInvalidToken
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= lastUsedGranularity {
		if err := s.storage.TouchLastUsed(ctx, t.ID, now, apitoken.ClientIP(ctx)); err != nil {
			s.log.Debug("touch api token failed", zap.Error(err))
		}
	}
	return t, nil
}

// hashToken returns hex(SHA-256(plain)). A fast hash is fine here: tokens
// carry 256 bits of randomness, so brute force is not a concern.
func hashToken(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// normalizeScopes validates and de-duplicates scopes.
func normalizeScopes(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, sc := range in {
		sc = strings.TrimSpace(sc)
		if !model.IsValidScope(sc) {
			return nil, apitoken.ErrInvalidScope
		}
		if !seen[sc] {
			seen[sc] = true
			out = append(out, sc)
		}
	}
	if len(out) == 0 {
		return nil, apitoken.ErrScopeRequired
	}
	return out, nil
}

// normalizeAreas trims and de-duplicates area names. Nil stays nil, which
// means "all areas".
func normalizeAreas(in []string) ([]string, error) {
	if len(in) > 20 {
		return nil, apitoken.ErrInvalidArea
	}
	var out []string
	for _, a := range in {
		a = strings.TrimSpace(a)
		if a == "" || len(a) > 60 {
			return nil, apitoken.ErrInvalidArea
		}
		if !areascope.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out, nil
}

// dedupAreas drops names that became the same area after canonical
// spelling was applied ("work" and "Work" both resolving to "Work").
func dedupAreas(in []string) []string {
	var out []string
	for _, a := range in {
		if !areascope.Contains(out, a) {
			out = append(out, a)
		}
	}
	return out
}
