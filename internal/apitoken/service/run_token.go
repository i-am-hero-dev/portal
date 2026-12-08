package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/actor"
)

// MintRun makes a token for one agent run (HERO-165): an agent token that
// may read and write, limited to the run's task by the MCP run gate and to
// /mcp by the middleware, dead after RunTokenTTL or when the run ends. The
// tenant is given explicitly: the run service mints it on a runner request,
// which has no user session.
func (s *Service) MintRun(ctx context.Context, in *apitoken.RunTokenInput) (string, time.Time, error) {
	if in.TenantID == "" || in.RunID == "" || in.TaskID == "" || in.TaskKey == "" {
		return "", time.Time{}, errors.New("run token: tenant, run and task are required")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("generate token: %w", err)
	}
	plain := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	now := s.timeFn()
	exp := now.Add(apitoken.RunTokenTTL)
	t := &model.Token{
		TenantID: in.TenantID, Name: apitoken.RunTokenName(in.TaskKey),
		Hash: hashToken(plain), Prefix: plain[:len(tokenPrefix)+6],
		Scopes:    []string{model.ScopeTasksRead, model.ScopeTasksWrite},
		ActorType: string(actor.TypeAgent),
		RunID:     in.RunID, TaskID: in.TaskID, TaskKey: in.TaskKey, ProjectID: in.ProjectID,
		RunProjects: in.Projects,
		ExpiresAt: &exp, CreatedAt: now,
	}
	if err := s.storage.Create(ctx, t); err != nil {
		return "", time.Time{}, err
	}
	s.log.Info("run token minted", zap.String("run", in.RunID), zap.String("task", in.TaskKey), zap.Int("extraProjects", len(in.Projects)))
	return plain, exp, nil
}

// RevokeRun revokes the run's tokens.
func (s *Service) RevokeRun(ctx context.Context, tenantID, runID string) error {
	return s.storage.RevokeRun(ctx, tenantID, runID, s.timeFn())
}

// SetTimeFn replaces the clock (tests: expiry of run tokens).
func (s *Service) SetTimeFn(f func() time.Time) { s.timeFn = f }

// runTokenIDLister is the storage's RunTokenIDs.
type runTokenIDLister interface {
	RunTokenIDs(ctx context.Context, tenantID, runID string) ([]string, error)
}

// RunTokenIDs lists the ids of the run's tokens (HERO-288).
func (s *Service) RunTokenIDs(ctx context.Context, tenantID, runID string) ([]string, error) {
	l, ok := s.storage.(runTokenIDLister)
	if !ok {
		return nil, nil
	}
	return l.RunTokenIDs(ctx, tenantID, runID)
}
