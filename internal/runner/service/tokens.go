package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// RunTokens mints and revokes task-scoped MCP tokens (apitoken service).
type RunTokens interface {
	MintRun(ctx context.Context, in *apitoken.RunTokenInput) (string, time.Time, error)
	RevokeRun(ctx context.Context, tenantID, runID string) error
}

// SetTokens enables task-scoped MCP tokens for agent runs (HERO-165).
func (s *Runs) SetTokens(t RunTokens) { s.tokens = t }

// EndRunner ends the live runs of a revoked runner: they fail with the
// reason and their tokens die with them.
func (s *Runs) EndRunner(ctx context.Context, runnerID bson.ObjectID) error {
	rs, err := s.cfg.Runs.LiveByRunner(ctx, runnerID)
	if err != nil {
		return err
	}
	for _, r := range rs {
		s.end(ctx, r, model.RunFailed, "the runner was revoked")
	}
	return nil
}

// needsToken: only auto runs get one. A test run runs no agent; a
// hands-on run uses the owner's own Claude on their machine (HERO-159).
func needsToken(r *model.Run) bool { return r.Mode == model.ModeAuto }

// issueToken mints the run's token and records issued + expiry on the run.
func (s *Runs) issueToken(ctx context.Context, r *model.Run, t *taskmodel.Task) {
	if s.tokens == nil || !needsToken(r) {
		return
	}
	plain, exp, err := s.tokens.MintRun(ctx, &apitoken.RunTokenInput{
		TenantID: r.TenantID, RunID: r.ID.Hex(), TaskID: r.TaskID.Hex(), TaskKey: r.TaskKey, ProjectID: t.ProjectID.Hex(),
		Projects: runProjects(t),
	})
	if err != nil {
		s.cfg.Log.Error("mint run token", zap.String("run", r.ID.Hex()), zap.Error(err))
		return
	}
	ok, err := s.cfg.Runs.SetIfLive(ctx, r.TenantID, r.ID, bson.D{{Key: "tokenState", Value: model.TokenIssued}, {Key: "tokenExpiresAt", Value: exp}})
	if err != nil || !ok {
		// The run ended meanwhile (stop, revoke): the fresh token must not
		// outlive it, and the runner must not get it (HERO-156 review).
		if rerr := s.tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex()); rerr != nil {
			s.cfg.Log.Error("revoke a token of an ended run", zap.String("run", r.ID.Hex()), zap.Error(rerr))
		}
		return
	}
	r.MCPToken, r.TokenState, r.TokenExpiresAt = plain, model.TokenIssued, &exp
}

// revokeToken ends the run's token: the agent is done (exited) or the run
// is over. Revoking twice is harmless.
//
// It does not trust r.TokenState: a lease running at the same moment may
// have issued one after r was read, so every auto run's tokens are revoked
// (RevokeRun is idempotent, HERO-156 review).
func (s *Runs) revokeToken(ctx context.Context, r *model.Run) {
	if s.tokens == nil || !needsToken(r) {
		return
	}
	if err := s.tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex()); err != nil {
		s.cfg.Log.Error("revoke run token", zap.String("run", r.ID.Hex()), zap.Error(err))
		return
	}
	r.TokenState = model.TokenRevoked
	if err := s.cfg.Runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "tokenState", Value: model.TokenRevoked}}); err != nil {
		s.cfg.Log.Warn("record run token revoked", zap.Error(err))
	}
	s.releaseRunClaim(ctx, r)
}

// RunClaims drops the claims an ended run's tokens held (HERO-288).
type RunClaims interface {
	ReleaseClaimsOf(ctx context.Context, actorIDs []string, holder string) error
}

// RunTokenIDs lists the ids of a run's tokens (HERO-288).
type RunTokenIDs interface {
	RunTokenIDs(ctx context.Context, tenantID, runID string) ([]string, error)
}

// releaseRunClaim: with its token revoked, the run's agent can no longer
// release its claims, and a new run of the task would be refused until the
// lease ran out. Released by the run's token ids: the task and its
// subtasks, never a claim of a newer run (HERO-288 review).
func (s *Runs) releaseRunClaim(ctx context.Context, r *model.Run) {
	rc, ok := s.cfg.Tasks.(RunClaims)
	ids, ok2 := s.tokens.(RunTokenIDs)
	if !ok || !ok2 {
		return
	}
	if err := ReleaseRunClaims(tenant.Set(ctx, r.TenantID), ids, rc, r); err != nil {
		s.cfg.Log.Warn("release the run's claims", zap.String("run", r.ID.Hex()), zap.Error(err))
	}
}

// ReleaseRunClaims frees the claims of the run's tokens; the Temporal
// deadline path (run failed by the workflow) uses it too.
func ReleaseRunClaims(ctx context.Context, ids RunTokenIDs, rc RunClaims, r *model.Run) error {
	list, err := ids.RunTokenIDs(ctx, r.TenantID, r.ID.Hex())
	if err != nil {
		return err
	}
	return rc.ReleaseClaimsOf(ctx, list, apitoken.RunTokenName(r.TaskKey))
}

// runProjects copies the task's run scope (HERO-286) onto the token.
func runProjects(t *taskmodel.Task) []apitokenmodel.RunProject {
	out := make([]apitokenmodel.RunProject, 0, len(t.RunScope))
	for _, e := range t.RunScope {
		out = append(out, apitokenmodel.RunProject{Key: e.Project, Write: e.Write})
	}
	return out
}
