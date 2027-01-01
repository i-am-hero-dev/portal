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
	"iamhero.dev/pkg/logctx"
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
	t := &model.Token{
		TenantID: in.TenantID, UserID: in.UserID, Name: apitoken.RunTokenName(in.TaskKey),
		Role: model.KeyExecutor, Scopes: model.RoleScopes(model.KeyExecutor),
		RunID: in.RunID, TaskID: in.TaskID, TaskKey: in.TaskKey, ProjectID: in.ProjectID,
		RunProjects: in.Projects,
	}
	if len(in.ReviewKeys) > 0 {
		t.Name, t.RunRole, t.ReviewKeys, t.RunProjects = "review of "+in.TaskKey, model.RoleReviewer, in.ReviewKeys, nil
		t.ReviewID, t.ReviewSession, t.Answers, t.Reads = in.ReviewID, in.ReviewSession, in.Answers, in.Reads
		t.Role, t.Scopes = model.KeyTechnicalLead, model.RoleScopes(model.KeyTechnicalLead)
	}
	plain, exp, err := s.storeRunToken(ctx, t)
	if err != nil {
		return "", time.Time{}, err
	}
	logctx.L(ctx, s.log).Info("run token minted", zap.String("run", in.RunID), zap.String("task", in.TaskKey), zap.Int("extraProjects", len(in.Projects)))
	return plain, exp, nil
}

// MintOrchestrator makes the token of a run that orchestrates one project. It
// lives and dies like the token of any run; the MCP run gate keeps it to its
// own list of tools and to that project.
func (s *Service) MintOrchestrator(ctx context.Context, in *apitoken.OrchestratorTokenInput) (string, time.Time, error) {
	if in.TenantID == "" || in.UserID == "" || in.RunID == "" || in.ProjectID == "" || in.ProjectKey == "" {
		return "", time.Time{}, errors.New("orchestrator token: tenant, owner, run and project are required")
	}
	plain, exp, err := s.storeRunToken(ctx, &model.Token{
		TenantID: in.TenantID, UserID: in.UserID, Name: "orchestrator of " + in.ProjectKey,
		// The run gate keeps the right to decide releases to marks in its project.
		Role: model.KeyDispatcher, Scopes: append(model.RoleScopes(model.KeyDispatcher), model.ScopeReleasesWrite),
		RunID: in.RunID, RunRole: model.RoleOrchestrator, ProjectID: in.ProjectID, ProjectKey: in.ProjectKey,
	})
	if err != nil {
		return "", time.Time{}, err
	}
	logctx.L(ctx, s.log).Info("orchestrator token minted", zap.String("run", in.RunID), zap.String("project", in.ProjectKey))
	return plain, exp, nil
}

// storeRunToken adds the secret, the actor and the expiry every run token has.
func (s *Service) storeRunToken(ctx context.Context, t *model.Token) (string, time.Time, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("generate token: %w", err)
	}
	plain := tokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	now := s.timeFn()
	exp := now.Add(apitoken.RunTokenTTL)
	t.Hash, t.Prefix = hashToken(plain), plain[:len(tokenPrefix)+6]
	t.ActorType, t.ExpiresAt, t.CreatedAt = string(actor.TypeAgent), &exp, now
	if err := s.storage.Create(ctx, t); err != nil {
		return "", time.Time{}, err
	}
	return plain, exp, nil
}

// RevokeRun revokes the run's tokens.
func (s *Service) RevokeRun(ctx context.Context, tenantID, runID string) error {
	return s.storage.RevokeRun(ctx, tenantID, runID, s.timeFn())
}

// ExtendRun gives the run's tokens a whole RunTokenTTL from now and returns their
// new end. An expired or revoked one stays dead.
func (s *Service) ExtendRun(ctx context.Context, tenantID, runID string) (time.Time, error) {
	now := s.timeFn()
	until := now.Add(apitoken.RunTokenTTL)
	return until, s.storage.ExtendRun(ctx, tenantID, runID, now, until)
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
