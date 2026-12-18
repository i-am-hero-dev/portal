// Package service implements the runner registry: pairing by code, runner
// tokens, listing and revoking machines.
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"iamhero.dev/internal/runner/release"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/sealbox"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// tokenPrefix marks runner tokens ("ihrn_"), unlike API tokens ("ihr_"),
// so secret scanners, logs and the API token middleware can tell them apart.
const tokenPrefix = "ihrn_"

// TokenPrefix is exported for the hub, which keeps runner tokens away from
// the API token middleware.
const TokenPrefix = tokenPrefix

var _ runner.Service = (*Service)(nil)

// Config holds the service dependencies; all are required.
type Config struct {
	Storage  runner.Storage
	Pairings runner.PairingStore
	Limiter  runner.Limiter
	Log      *zap.Logger
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	if c.Storage == nil || c.Pairings == nil || c.Limiter == nil || c.Log == nil {
		return errors.New("runner service: storage, pairings, limiter and logger are required")
	}
	return nil
}

// Service implements runner.Service.
type Service struct {
	cfg    Config
	timeFn func() time.Time
	plan   entitlements.Checker // optional: runner cap (HERO-260)
	limits claudelimits.Storage // optional: the history of each profile's usage
}

// New creates the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Service{cfg: cfg, timeFn: utc.DefaultTimeFn()}, nil
}

// SetTimeFn replaces the clock (tests).
func (s *Service) SetTimeFn(f func() time.Time) { s.timeFn = f }

// List returns the tenant's runners that are not revoked.
func (s *Service) List(ctx context.Context) ([]*model.Runner, error) {
	return s.cfg.Storage.FindActive(ctx)
}

// ListRevoked returns the revoked runners; the page asks for them with ?revoked=1.
func (s *Service) ListRevoked(ctx context.Context) ([]*model.Runner, error) {
	return s.cfg.Storage.FindRevoked(ctx)
}

// CountRevoked counts the revoked runners for the "revoked (N)" link.
func (s *Service) CountRevoked(ctx context.Context) (int, error) {
	return s.cfg.Storage.CountRevoked(ctx)
}

// Revoke cuts a runner off: its token stops working on the next call.
func (s *Service) Revoke(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return runner.ErrNotFound
	}
	if err := s.cfg.Storage.Revoke(ctx, oid, s.timeFn()); err != nil {
		return err
	}
	s.cfg.Log.Info("runner revoked", zap.String("runner", id), zap.String("tenant", tenant.Get(ctx)))
	return nil
}

// Authenticate resolves a plain runner token.
func (s *Service) Authenticate(ctx context.Context, plain string) (*model.Runner, error) {
	if !strings.HasPrefix(plain, tokenPrefix) {
		return nil, runner.ErrInvalidToken
	}
	return s.cfg.Storage.FindActiveByHash(ctx, hashOf(plain))
}

// Hello stores what the runner reported. The status is runner-supplied, so
// it is size-checked before it reaches the database or a page.
func (s *Service) Hello(ctx context.Context, r *model.Runner, st *model.Status) error {
	if err := validStatus(st); err != nil {
		return err
	}
	st.Profiles = model.CleanProfiles(st.Profiles)
	// The default-login answer is not part of the shown status; finishDefault stores it.
	answer := st.DefaultChange
	st.DefaultChange = nil
	st.Machine = st.Machine.Clean() // text from the machine: repaired and clipped, never a reason to refuse the hello
	// An older runner cannot warn about itself, so the hub adds the line to
	// what it stores: Settings → Runners shows it next to the machine's own
	// checks. Not an error: such a runner keeps working (HERO-222).
	if st.Protocol < model.ProtocolVersion {
		st.Doctor = append(st.Doctor, ProtocolCheck(st.Protocol))
	}
	now := s.timeFn()
	cleanLimits(st.Profiles, now)
	if err := s.cfg.Storage.Touch(ctx, r.ID, st, now); err != nil {
		return err
	}
	s.recordLimits(ctx, r, st.Profiles, now)
	return s.finishDefault(ctx, r, answer)
}

// TakeRemove hands the runner its queued folder removals (HERO-178).
func (s *Service) TakeRemove(ctx context.Context, r *model.Runner) ([]model.RemoveRequest, error) {
	return s.cfg.Storage.TakeRemove(ctx, r.ID)
}

// RequestRemove queues the removal of a folder the runner reported; a
// path it did not report is refused here (the runner checks again).
func (s *Service) RequestRemove(ctx context.Context, runnerID, path string, discard bool) error {
	id, err := bson.ObjectIDFromHex(runnerID)
	if err != nil {
		return errx.NotFound("runner not found")
	}
	rs, err := s.cfg.Storage.FindByTenant(ctx)
	if err != nil {
		return err
	}
	for _, r := range rs {
		if r.ID != id || r.RevokedAt != nil {
			continue
		}
		for _, f := range r.Status.Folders {
			if f.Path == path {
				return s.cfg.Storage.RequestRemove(ctx, id, model.RemoveRequest{Path: path, Discard: discard})
			}
		}
		return errx.Validation("that folder is not one the runner reported")
	}
	return errx.NotFound("runner not found")
}

// Doctor limits: a status comes from the machine and is stored and shown.
const (
	maxDoctorLines = 40
	maxTextLen     = 300
	maxFolders     = 200
)

func validStatus(st *model.Status) error {
	if len(st.Version) > 64 || len(st.Doctor) > maxDoctorLines || st.MaxRuns < 0 || st.MaxRuns > 100 || st.MinFreeGB < 0 {
		return runner.ErrBadStatusText
	}
	if st.PublicKey != "" {
		if _, err := sealbox.DecodeKey(st.PublicKey); err != nil {
			return runner.ErrBadStatusText
		}
	}
	if len(st.Folders) > maxFolders || len(st.Removals) > maxFolders || len(st.Modes) > 3 {
		return runner.ErrBadStatusText
	}
	if st.Platform != "" && !release.ValidPlatform(st.Platform) {
		return runner.ErrBadStatusText
	}
	if len(st.Pipelines) > 20 || len(st.Profiles) > model.MaxProfiles {
		return runner.ErrBadStatusText
	}
	for _, p := range st.Pipelines {
		if !model.PipelineRe.MatchString(p) {
			return runner.ErrBadStatusText
		}
	}
	for _, m := range st.Modes {
		switch m {
		case model.ModeTest, model.ModeAuto, model.ModeHandsOn:
		default:
			return runner.ErrBadStatusText
		}
	}
	for _, f := range st.Folders {
		if len(f.Path) > maxTextLen || len(f.TaskKey) > 40 || len(f.Repo) > 200 || len(f.State) > 80 || len(f.Sweep) > maxTextLen {
			return runner.ErrBadStatusText
		}
	}
	for _, r := range st.Removals {
		if len(r.Path) > maxTextLen || len(r.Reason) > maxTextLen {
			return runner.ErrBadStatusText
		}
	}
	for _, c := range st.Doctor {
		switch c.Level {
		case model.CheckOK, model.CheckWarn, model.CheckFail:
		default:
			return runner.ErrBadStatusText
		}
		if len(c.Name) > 80 || len(c.Detail) > maxTextLen || len(c.Fix) > maxTextLen {
			return runner.ErrBadStatusText
		}
	}
	return nil
}

// nameRe is what a runner name may look like (the CLI derives it from the
// hostname the same way).
var nameRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// randomToken returns prefix + 256 random bits, URL-safe.
func randomToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("random bytes: %w", err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

// ProtocolCheck is the doctor line for a runner whose protocol version is
// older than the hub's (0 = built before the version existed).
func ProtocolCheck(runnerProtocol int) model.Check {
	return model.Check{
		Name: "protocol", Level: model.CheckWarn,
		Detail: fmt.Sprintf("this runner speaks protocol %d, the hub expects %d", runnerProtocol, model.ProtocolVersion),
		Fix:    "update the runner: build it, then iamhero install",
	}
}
