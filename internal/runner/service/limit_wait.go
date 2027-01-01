package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// limitChange is what a report says about the usage limit, as fields of the run.
// Only the report of a running agent says something: a heartbeat does not.
func (s *Runs) limitChange(ctx context.Context, prev *model.Run, rep *runner.Report, now time.Time) (bson.D, error) {
	waits := prev.Limit != nil && prev.Limit.EndedAt == nil
	if waits && rep.ExitCode != nil && *rep.ExitCode == 0 { // it got through, and no report said so
		return bson.D{{Key: model.LimitEndedAtField, Value: now}}, nil
	}
	if rep.State != model.RunRunning {
		return nil, nil
	}
	if rep.LimitUntil == nil {
		if !waits {
			return nil, nil
		}
		return bson.D{{Key: model.LimitEndedAtField, Value: now}}, nil
	}
	until := rep.LimitUntil.UTC().Truncate(time.Millisecond) // as it is stored
	if until.Sub(now) > model.MaxLimitWait {
		return nil, runner.ErrBadRunReport
	}
	if waits && prev.Limit.Until.Equal(until) {
		return nil, nil
	}
	w := &model.LimitWait{At: now, Until: until, Codex: model.PipelineOf(prev) == model.CodexPipeline}
	if !w.Codex {
		if w.EndpointOf = s.endpointOf(ctx, prev); w.EndpointOf != nil {
			w.EndpointBy = prev.Owner()
		}
	}
	return bson.D{{Key: model.LimitField, Value: w}}, nil
}

// loginWorks opens the login of a run that ended well for others: a limit that an
// earlier run ended with is over before its time, as after a change of the plan.
func (s *Runs) loginWorks(ctx context.Context, prev, r *model.Run) {
	if r.Mode != model.ModeAuto || r.RunnerID == nil || prev.ExitCode != nil || r.ExitCode == nil || *r.ExitCode != 0 {
		return
	}
	l := model.Login{RunnerID: *r.RunnerID, Codex: model.PipelineOf(r) == model.CodexPipeline}
	if !l.Codex {
		if l.EndpointOf = s.endpointOf(ctx, r); l.EndpointOf != nil {
			l.EndpointBy = r.Owner()
		}
	}
	if err := s.cfg.Runs.EndLoginLimit(ctx, r.TenantID, l, r.CreatedAt, s.timeFn()); err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("open a login after its usage limit", zap.String("run", r.ID.Hex()), zap.Error(err))
	}
}

// LimitWaits implements runner.RunService.
func (s *Runs) LimitWaits(ctx context.Context) ([]*model.Run, error) {
	return s.cfg.Runs.LimitWaits(ctx)
}

// endpointOf is the project whose own model endpoint the run uses, nil when it
// uses the login of its computer.
func (s *Runs) endpointOf(ctx context.Context, r *model.Run) *bson.ObjectID {
	if s.endpoints == nil {
		return nil
	}
	t, err := s.cfg.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err == nil {
		var own bool
		if _, _, own, err = s.endpoints.Resolve(ctx, r.TenantID, r.Owner(), t.ProjectID); err == nil && own {
			return &t.ProjectID
		}
	}
	if err != nil {
		logctx.L(ctx, s.cfg.Log).Warn("whose usage limit it is", zap.String("run", r.ID.Hex()), zap.Error(err))
	}
	return nil
}

// LoginLimits finds the run that met the usage limit of a login.
type LoginLimits interface {
	LoginLimit(ctx context.Context, l model.Login, now time.Time) (*model.Run, error)
}

// notLimited refuses with *reaction.NotNow while the login is at its limit: a run
// started now would only wait beside the one that found it.
func notLimited(ctx context.Context, limits LoginLimits, l model.Login, now time.Time) error {
	r, err := limits.LoginLimit(ctx, l, now)
	if err != nil || r == nil {
		return err
	}
	who := "Claude"
	if l.Codex {
		who = "Codex"
	}
	refused := errx.Conflict("the " + who + " login is at its usage limit, no new session starts on it: waiting for the limit reset at " + r.Limit.Clock())
	return &reaction.NotNow{Why: refused.Error(), Err: refused}
}

// ClaudeLogins says which login a hosted Claude session of a project would use.
type ClaudeLogins struct {
	Limits    LoginLimits
	Endpoints interface {
		ForProject(ctx context.Context, tenantID, ownerID string, projectID bson.ObjectID) (*model.Endpoint, error)
	}
	Now func() time.Time
}

func (c *ClaudeLogins) free(ctx context.Context, projectID bson.ObjectID, rn *model.Runner) error {
	if c == nil {
		return nil
	}
	l := model.Login{RunnerID: rn.ID}
	_, err := c.Endpoints.ForProject(ctx, tenant.MustGet(ctx), caller(ctx), projectID)
	switch {
	case err == nil:
		l.EndpointOf, l.EndpointBy = &projectID, caller(ctx)
	case !errors.Is(err, storage.ErrNoEndpoint):
		return err
	}
	return notLimited(ctx, c.Limits, l, c.Now())
}

// ReviewHolds keeps a review in progress while its reviewer waits (task storage).
type ReviewHolds interface {
	ExtendReviewHold(ctx context.Context, taskID, id bson.ObjectID, until time.Time) error
}

// SetReviewHolds is optional: without it a review can run out during a wait.
func (s *Runs) SetReviewHolds(h ReviewHolds) { s.reviewHolds = h }

// reviewTime is what a hosted reviewer has after a wait: that of a new review.
const reviewTime = 2 * time.Hour

// RunTokenExtender keeps the tokens of a run alive (apitoken service).
type RunTokenExtender interface {
	ExtendRun(ctx context.Context, tenantID, runID string) (until time.Time, err error)
}

// tokenRenewal is how much of a token's life may pass before it is extended.
const tokenRenewal = time.Hour

// keepDuringLimit keeps what a waiting run needs after the reset: its access to
// iamhero and its hosted review. Every heartbeat comes here, so what fails is tried
// again with the next one, and the token of a run that died ends within a day.
func (s *Runs) keepDuringLimit(ctx context.Context, r *model.Run, now time.Time) {
	if !r.WaitsForLimit() {
		return
	}
	log := logctx.L(ctx, s.cfg.Log).With(zap.String("run", r.ID.Hex()))
	if x, can := s.tokens.(RunTokenExtender); can && r.TokenState == model.TokenIssued && r.TokenExpiresAt != nil && r.TokenExpiresAt.Sub(now) < apitoken.RunTokenTTL-tokenRenewal {
		until, err := x.ExtendRun(ctx, r.TenantID, r.ID.Hex())
		if err == nil {
			err = s.cfg.Runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "tokenExpiresAt", Value: until}})
		}
		if err != nil {
			log.Warn("extend the token during a usage limit", zap.Error(err))
		}
	}
	until := r.Limit.Until.Add(reviewTime)
	if s.reviewHolds == nil || r.CommitReview == nil || r.Limit.ReviewUntil.Equal(until) {
		return
	}
	err := s.reviewHolds.ExtendReviewHold(ctx, r.TaskID, r.CommitReview.ReviewID, until)
	if err == nil {
		err = s.cfg.Runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: model.LimitReviewField, Value: until}})
	}
	if err != nil {
		log.Warn("keep the review during a usage limit", zap.Error(err))
	}
}

// loginOf is the login that the run would use on this computer.
func (s *Runs) loginOf(ctx context.Context, runnerID, projectID bson.ObjectID, r *model.Run) (model.Login, error) {
	l := model.Login{RunnerID: runnerID, Codex: model.PipelineOf(r) == model.CodexPipeline}
	if l.Codex || s.endpoints == nil {
		return l, nil
	}
	_, _, own, err := s.endpoints.Resolve(ctx, r.TenantID, r.Owner(), projectID)
	if err == nil && own {
		l.EndpointOf, l.EndpointBy = &projectID, r.Owner()
	}
	return l, err
}

// holdAtLimit reports whether the queued run stays queued, as its login on the
// computer that asks for work is at its limit. Another computer may take it at once;
// the earliest reset among them is noted, and its time in the queue starts there.
func (s *Runs) holdAtLimit(ctx context.Context, rn *model.Runner, q *model.Run, projectID bson.ObjectID) (bool, error) {
	if !q.DefersAtLimit() {
		return false, nil
	}
	now := s.timeFn()
	l, err := s.loginOf(ctx, rn.ID, projectID, q)
	if err != nil { // it must not stop the work behind it: the run starts, and says what is wrong
		logctx.L(ctx, s.cfg.Log).Error("which login a queued run would use", zap.String("run", q.ID.Hex()), zap.Error(err))
		return false, nil
	}
	by, err := s.cfg.Runs.LoginLimit(ctx, l, now)
	if err != nil || by == nil {
		return false, err
	}
	until := by.Limit.Until
	if q.HeldAtLimit(now) && !until.Before(q.Held.Until) {
		return true, nil
	}
	if s.reviewHolds != nil && q.CommitReview != nil {
		if err = s.reviewHolds.ExtendReviewHold(ctx, q.TaskID, q.CommitReview.ReviewID, until.Add(reviewTime)); err != nil {
			return true, err
		}
	}
	held, err := s.cfg.Runs.SetIfQueued(ctx, q.TenantID, q.ID, bson.D{{Key: model.HeldField, Value: &model.LimitWait{At: now, Until: until, Codex: l.Codex}}})
	if held {
		s.changed(q)
	}
	return true, err
}

// agentMayStart refuses a run that an agent asks for on a computer whose login is
// at its limit. Without a computer it is queued, see holdAtLimit. A person may
// always start one: it waits by itself.
func (s *Runs) agentMayStart(ctx context.Context, projectID bson.ObjectID, r *model.Run) error {
	if r.Mode != model.ModeAuto || r.PinnedRunnerID == nil || !r.ByAgent {
		return nil
	}
	l, err := s.loginOf(ctx, *r.PinnedRunnerID, projectID, r)
	if err != nil {
		return err
	}
	return notLimited(ctx, s.cfg.Runs, l, s.timeFn())
}

// loginFree refuses a review whose reviewer, a Claude model or "" for Codex, has a
// login at its limit.
func (s *CommitReviews) loginFree(ctx context.Context, t *taskmodel.Task, rn *model.Runner, claude string) error {
	if claude != "" {
		return s.Logins.free(ctx, t.ProjectID, rn)
	}
	return notLimited(ctx, s.Runs, model.Login{RunnerID: rn.ID, Codex: true}, s.Now())
}
