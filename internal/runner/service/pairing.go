package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/tenant"
)

// Rate limits of the pairing endpoints. Starting is public (the machine has
// no credentials yet), deciding needs a signed-in owner; both only brake
// guessing and spamming.
const (
	startLimit  = 10
	decideLimit = 20
	limitWindow = 10 * time.Minute
)

// StartPairing opens a pairing for a machine: a short code for the owner
// and a secret for the machine.
func (s *Service) StartPairing(ctx context.Context, name, host, ip string) (*runner.Started, error) {
	if !nameRe.MatchString(name) {
		return nil, runner.ErrBadName
	}
	if len(host) > 253 {
		host = host[:253]
	}
	if ok, err := s.cfg.Limiter.Allow(ctx, "runnerpair:ip:"+ip, startLimit, limitWindow); err != nil || !ok {
		return nil, limited(err)
	}
	secret, err := randomToken("")
	if err != nil {
		return nil, err
	}
	// Same code alphabet as device sign-in: no I/L/O/0/1 to misread.
	for range 5 {
		code, err := devicelogin.NewUserCode()
		if err != nil {
			return nil, err
		}
		p := &model.Pairing{
			Code: code, SecretHash: hashOf(secret), Name: name, Host: host, IP: ip,
			CreatedAt: s.timeFn(), State: model.PairPending,
		}
		ok, err := s.cfg.Pairings.Create(ctx, p)
		if err != nil {
			return nil, err
		}
		if ok {
			return &runner.Started{Code: code, Secret: secret}, nil
		}
	}
	return nil, errors.New("start pairing: no free code after 5 tries")
}

// NormalizeCode turns what the owner typed ("abcd efgh", "ABCD-EFGH") into
// the stored form.
func NormalizeCode(s string) string {
	s = strings.ToUpper(s)
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune(devicelogin.UserCodeAlphabet, r) {
			return r
		}
		return -1
	}, s)
}

// Pending returns the pairing behind a code, for the owner to compare the
// machine name, host and address before approving.
func (s *Service) Pending(ctx context.Context, code string) (*model.Pairing, error) {
	if ok, err := s.cfg.Limiter.Allow(ctx, "runnerpair:user:"+tenant.MustGet(ctx), decideLimit, limitWindow); err != nil || !ok {
		return nil, limited(err)
	}
	p, err := s.cfg.Pairings.ByCode(ctx, NormalizeCode(code))
	if err != nil {
		return nil, err
	}
	if p.State != model.PairPending {
		return nil, runner.ErrPairDecided
	}
	return p, nil
}

// Decide approves (binding it to the tenant in ctx) or denies a pairing.
func (s *Service) Decide(ctx context.Context, code string, approve bool) error {
	p, err := s.Pending(ctx, code)
	if err != nil {
		return err
	}
	p.State = model.PairDenied
	if approve {
		if err := s.checkRunnerPlan(ctx); err != nil {
			return err
		}
		p.State, p.TenantID = model.PairApproved, tenant.MustGet(ctx)
	}
	if err := s.cfg.Pairings.SaveDecision(ctx, p); err != nil {
		return err
	}
	s.cfg.Log.Info("runner pairing decided", zap.String("name", p.Name), zap.String("state", p.State), zap.String("tenant", tenant.Get(ctx)))
	return nil
}

// PollPairing tells the machine where its pairing stands. The approved poll
// takes the pairing out of Redis and mints the token, so it is handed out
// once and never rests anywhere in plain form.
func (s *Service) PollPairing(ctx context.Context, secret string) (*runner.Poll, error) {
	h := hashOf(secret)
	p, err := s.cfg.Pairings.BySecretHash(ctx, h)
	if err != nil {
		return nil, err
	}
	if p.State != model.PairApproved {
		return &runner.Poll{State: p.State}, nil
	}
	if p, err = s.cfg.Pairings.Take(ctx, h); err != nil {
		return nil, err // a second poll lost the race: not found
	}
	token, err := randomToken(tokenPrefix)
	if err != nil {
		return nil, err
	}
	r := &model.Runner{
		TenantID: p.TenantID, Name: p.Name, Host: p.Host,
		TokenHash: hashOf(token), TokenPrefix: token[:len(tokenPrefix)+6],
		CreatedAt: s.timeFn(),
	}
	if err := s.cfg.Storage.Create(ctx, r); err != nil {
		return nil, fmt.Errorf("create runner: %w", err)
	}
	s.cfg.Log.Info("runner paired", zap.String("runner", r.ID.Hex()), zap.String("name", r.Name), zap.String("tenant", r.TenantID))
	return &runner.Poll{State: model.PairApproved, Token: token, Runner: r}, nil
}

func limited(err error) error {
	if err != nil {
		return fmt.Errorf("rate limit: %w", err)
	}
	return runner.ErrRateLimited
}
