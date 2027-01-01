// Package service implements hookpair: pairing by code, then one hook token.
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
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/hookpair"
	"iamhero.dev/internal/hookpair/proto"
	"iamhero.dev/internal/runner"
	rmodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Rate limits: starting is public (no credentials yet), deciding needs a
// signed-in owner; both only brake guessing and spamming.
const (
	startLimit  = 30
	decideLimit = 20
	limitWindow = 10 * time.Minute
	maxNameLen  = 100
)

// Config holds the dependencies; all are required.
type Config struct {
	Pairings runner.PairingStore
	Limiter  runner.Limiter
	Tokens   hookpair.Minter
	Log      *zap.Logger
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	if c.Pairings == nil || c.Limiter == nil || c.Tokens == nil || c.Log == nil {
		return errors.New("hookpair service: pairings, limiter, tokens and logger are required")
	}
	return nil
}

// Service pairs machines for hook tokens.
type Service struct {
	cfg Config
	// runners creates the runner a login may ask for; nil: never.
	runners hookpair.RunnerMinter
}

// SetRunners lets an approved login also pair the machine as a runner. It
// is set after both services exist (the runner wiring comes first).
func (s *Service) SetRunners(r hookpair.RunnerMinter) { s.runners = r }

// New creates the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Service{cfg: cfg}, nil
}

// Start opens a pairing: a short code for the owner, a secret for the
// machine. name is the token's name, host and ip are shown to the owner.
func (s *Service) Start(ctx context.Context, name, host, ip, runnerName string) (*hookpair.Started, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxNameLen {
		return nil, hookpair.ErrBadName
	}
	if len(host) > 253 {
		host = host[:253]
	}
	if utf8.RuneCountInString(runnerName) > maxNameLen {
		return nil, hookpair.ErrBadName
	}
	if ok, err := s.cfg.Limiter.Allow(ctx, "hookpair:ip:"+ip, startLimit, limitWindow); err != nil || !ok {
		return nil, limited(err)
	}
	secret, err := randomSecret()
	if err != nil {
		return nil, err
	}
	// Same code alphabet as device sign-in: no I/L/O/0/1 to misread.
	for range 5 {
		code, err := devicelogin.NewUserCode()
		if err != nil {
			return nil, err
		}
		p := &rmodel.Pairing{Code: code, SecretHash: hashOf(secret), Name: name, Host: host, IP: ip, CreatedAt: utc.Now(), State: rmodel.PairPending, RunnerName: runnerName}
		ok, err := s.cfg.Pairings.Create(ctx, p)
		if err != nil {
			return nil, err
		}
		if ok {
			return &hookpair.Started{Code: code, Secret: secret}, nil
		}
	}
	return nil, errors.New("start hook login: no free code after 5 tries")
}

// Pending returns the pairing behind a typed code, for the owner to compare
// the machine and address before approving. Needs a tenant in ctx.
func (s *Service) Pending(ctx context.Context, code string) (*rmodel.Pairing, error) {
	if ok, err := s.cfg.Limiter.Allow(ctx, "hookpair:user:"+actor.OwnerOr(ctx, tenant.MustGet(ctx)), decideLimit, limitWindow); err != nil || !ok {
		return nil, limited(err)
	}
	p, err := s.cfg.Pairings.ByCode(ctx, NormalizeCode(code))
	if err != nil {
		return nil, err
	}
	if p.State != rmodel.PairPending {
		return nil, runner.ErrPairDecided
	}
	return p, nil
}

// Decide approves (binding the pairing to the tenant in ctx) or denies it.
func (s *Service) Decide(ctx context.Context, code string, approve bool) error {
	p, err := s.Pending(ctx, code)
	if err != nil {
		return err
	}
	p.State = rmodel.PairDenied
	if approve {
		p.State, p.TenantID, p.UserID = rmodel.PairApproved, tenant.MustGet(ctx), actor.Owner(ctx)
	}
	if err := s.cfg.Pairings.SaveDecision(ctx, p); err != nil {
		return err
	}
	logctx.L(ctx, s.cfg.Log).Info("hook login decided", zap.String("name", p.Name), zap.String("state", p.State), zap.String("tenant", tenant.Get(ctx)))
	return nil
}

// Poll tells the machine where its pairing stands. The approved poll takes
// the pairing out of Redis and mints the token, so it is handed out once
// and never rests anywhere in plain form.
func (s *Service) Poll(ctx context.Context, secret string) (*hookpair.Poll, error) {
	h := hashOf(secret)
	p, err := s.cfg.Pairings.BySecretHash(ctx, h)
	if err != nil {
		return nil, err
	}
	if p.State != rmodel.PairApproved {
		return &hookpair.Poll{State: p.State}, nil
	}
	if p, err = s.cfg.Pairings.Take(ctx, h); err != nil {
		return nil, err // a second poll lost the race: not found
	}
	// The machine has no session: the token is minted for the tenant that
	// approved. An agent token marks the hook's writes as the agent's.
	_, plain, err := s.cfg.Tokens.Create(actor.WithOwner(tenant.Set(ctx, p.TenantID), p.UserID), &apitoken.CreateInput{
		Name: p.Name, ActorType: string(actor.TypeAgent),
		Scopes:  []string{model.ScopeTasksRead, model.ScopeTasksWrite},
		Purpose: apitoken.PurposeComputer,
	})
	if err != nil {
		return nil, fmt.Errorf("mint hook token: %w", err)
	}
	logctx.L(ctx, s.cfg.Log).Info("hook token paired", zap.String("name", p.Name), zap.String("tenant", p.TenantID))
	out := &hookpair.Poll{State: proto.StateApproved, Token: plain}
	s.mintRunner(actor.WithOwner(tenant.Set(ctx, p.TenantID), p.UserID), p, out)
	return out, nil
}

// mintRunner creates the runner the login asked for. A failure (plan cap,
// bad name) does not take the hook token back: the machine is told why and
// can pair the runner later with `iamhero connect`.
func (s *Service) mintRunner(ctx context.Context, p *rmodel.Pairing, out *hookpair.Poll) {
	if p.RunnerName == "" {
		return
	}
	if s.runners == nil {
		out.RunnerError = "this hub does not pair runners at login"
		return
	}
	tok, r, err := s.runners.MintRunner(ctx, p.RunnerName, p.Host)
	if err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("runner at login refused", zap.String("name", p.RunnerName), zap.Error(err))
		out.RunnerError = err.Error()
		return
	}
	out.RunnerToken, out.RunnerID, out.RunnerName = tok, r.ID.Hex(), r.Name
}

// NormalizeCode turns what the owner typed ("abcd efgh", "ABCD-EFGH") into
// the stored form.
func NormalizeCode(s string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(devicelogin.UserCodeAlphabet, r) {
			return r
		}
		return -1
	}, strings.ToUpper(s))
}

func limited(err error) error {
	if err != nil {
		return fmt.Errorf("rate limit: %w", err)
	}
	return hookpair.ErrRateLimited
}

func hashOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func randomSecret() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
