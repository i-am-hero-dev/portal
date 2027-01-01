package vault

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/audit"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
	"iamhero.dev/pkg/vaultlink"
)

// Service is the vault use cases: create, enroll, heartbeat, mint, usage.
type Service struct {
	store Storage
	keys  *Keyring // nil: links are off (no signing key configured)
	audit audit.Service
	usage usageGuard // rate limit and repeat filter for usage reports
	// changed is optional, see OnListChange.
	changed func(owner string)
}

// OnListChange sets what runs after the vaults of a person, or what their
// machines say, changed: the open Profile page lists them.
func (s *Service) OnListChange(f func(owner string)) { s.changed = f }

func (s *Service) noteChange(owner string) {
	if s.changed != nil {
		s.changed(owner)
	}
}

// New builds the service; keys may be nil (feature off), audit must be set.
func New(store Storage, keys *Keyring, aud audit.Service) *Service {
	return &Service{store: store, keys: keys, audit: aud}
}

// Enabled reports whether links can be minted.
func (s *Service) Enabled() bool { return s.keys != nil }

// ownVaults scopes ctx to the vaults of the person behind the request. A
// vault is one person's and is kept under their personal tenant (whose id is
// the user id), whichever tenant they work in now. A request that names no
// person keeps its tenant, which was the person before shared tenants.
func ownVaults(ctx context.Context) context.Context {
	return tenant.Set(ctx, actor.OwnerOr(ctx, tenant.MustGet(ctx)))
}

// List returns the vaults of the person behind the request.
func (s *Service) List(ctx context.Context) ([]*Vault, error) {
	if err := denyScoped(ctx); err != nil {
		return nil, err
	}
	return s.store.List(ownVaults(ctx))
}

// denyScoped refuses vault administration to a token or session limited to
// areas: a vault has no areas, and a fresh enroll code would let the caller
// replace the files-proxy token (HERO-333; same rule as Mint, HERO-127).
func denyScoped(ctx context.Context) error {
	if areascope.From(ctx) != nil {
		return errx.Forbidden("vault administration is not available to a token or session limited to areas")
	}
	return nil
}

// Create adds a vault for the person behind the request and returns its enroll code.
func (s *Service) Create(ctx context.Context, name string) (*Vault, string, error) {
	if err := denyScoped(ctx); err != nil {
		return nil, "", err
	}
	if !vaultlink.ValidName(name) {
		return nil, "", errx.Validation("vault name: letters, digits, _ and -, up to 64, e.g. notes")
	}
	ctx = ownVaults(ctx)
	v := &Vault{ID: bson.NewObjectID(), TenantID: tenant.MustGet(ctx), Name: name, CreatedAt: utc.Now()}
	if err := s.store.Insert(ctx, v); err != nil {
		return nil, "", err
	}
	s.noteChange(v.TenantID)
	code, err := s.NewEnrollCode(ctx, name)
	return v, code, err
}

// NewEnrollCode issues a fresh one-time code for an existing vault (machine
// moved or reinstalled). Enrolling with it replaces the old source token.
func (s *Service) NewEnrollCode(ctx context.Context, name string) (string, error) {
	if err := denyScoped(ctx); err != nil {
		return "", err
	}
	ctx = ownVaults(ctx)
	v, err := s.store.ByName(ctx, name)
	if err != nil {
		return "", err
	}
	code := rand.Text()
	if err := s.store.SetEnrollCode(ctx, v.ID, hashSecret(code), utc.Now().Add(EnrollTTL)); err != nil {
		return "", err
	}
	return code, nil
}

// SetDisabled turns a vault off or on.
func (s *Service) SetDisabled(ctx context.Context, name string, disabled bool) error {
	if err := denyScoped(ctx); err != nil {
		return err
	}
	ctx = ownVaults(ctx)
	v, err := s.store.ByName(ctx, name)
	if err != nil {
		return err
	}
	if err := s.store.SetDisabled(ctx, v.ID, disabled); err != nil {
		return err
	}
	s.noteChange(v.TenantID)
	return nil
}

// Enrolled is what a machine gets for a valid enroll code.
type Enrolled struct {
	VaultID string `json:"vault_id"`
	Name    string `json:"name"`
	Token   string `json:"token"`
}

// Enroll spends a code and returns the new source token (shown once).
func (s *Service) Enroll(ctx context.Context, code string) (*Enrolled, error) {
	token := "ihv_" + rand.Text() + rand.Text()
	v, err := s.store.Enroll(ctx, hashSecret(strings.TrimSpace(code)), hashSecret(token), utc.Now())
	if err != nil {
		return nil, errx.NotFound("enroll code is invalid, used or expired; create a new one")
	}
	s.noteChange(v.TenantID)
	return &Enrolled{VaultID: v.ID.Hex(), Name: v.Name, Token: token}, nil
}

// BeatIn is a heartbeat from a proxy.
type BeatIn struct {
	BaseURL   string    `json:"base_url"`
	Version   string    `json:"version"`
	StartedAt time.Time `json:"started_at"`
	Healthy   bool      `json:"healthy"`
	Files     int       `json:"files"`
}

// BeatOut tells the proxy who it is and which keys to trust.
type BeatOut struct {
	VaultID string            `json:"vault_id"`
	Name    string            `json:"name"`
	Keys    map[string]string `json:"keys"`
}

// Heartbeat records that the machine behind token is alive.
func (s *Service) Heartbeat(ctx context.Context, token string, in BeatIn) (*BeatOut, error) {
	v, err := s.byToken(ctx, token)
	if err != nil {
		return nil, err
	}
	base, err := checkBaseURL(in.BaseURL)
	if err != nil {
		return nil, err
	}
	// The URL is pinned by the first heartbeat after enroll: links are sent
	// there, so a stolen source token must not be able to move them to
	// another host. Moving the proxy = a new code in Profile and enroll.
	if v.BaseURL != "" && v.BaseURL != base {
		return nil, errx.Conflict("base_url differs from the one this source was enrolled with; issue a new code in Profile → Vaults and run files-proxy enroll again")
	}
	hb := Heartbeat{At: utc.Now(), Version: trim(in.Version, 64), StartedAt: in.StartedAt, Healthy: in.Healthy, Files: in.Files}
	if err := s.store.SaveBeat(ctx, v.ID, base, hb); err != nil {
		return nil, err
	}
	if b := v.Beat; !v.Online(hb.At) || v.BaseURL != base || b.Version != hb.Version || b.Files != hb.Files {
		s.noteChange(v.TenantID)
	}
	out := &BeatOut{VaultID: v.ID.Hex(), Name: v.Name, Keys: map[string]string{}}
	if s.keys != nil {
		out.Keys = s.keys.Public()
	}
	return out, nil
}

func (s *Service) byToken(ctx context.Context, token string) (*Vault, error) {
	if !strings.HasPrefix(token, "ihv_") {
		return nil, errx.Unauthorized("vault source token required")
	}
	v, err := s.store.ByToken(ctx, hashSecret(token))
	if err != nil {
		return nil, errx.Unauthorized("vault source token is unknown or the vault is disabled")
	}
	return v, nil
}

func hashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func trim(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
