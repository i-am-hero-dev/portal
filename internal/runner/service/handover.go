package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// EndpointResolver gives the run owner's model endpoint of the project.
type EndpointResolver interface {
	Resolve(ctx context.Context, tenantID, ownerID string, projectID bson.ObjectID) (base, key string, ok bool, err error)
}

// TaskStatus moves a task (the task service).
type TaskStatus interface {
	Update(ctx context.Context, id string, in *task.UpdateInput) (*taskmodel.Task, error)
}

// SetAgentRuns enables auto runs: the model endpoints and the task status
// for the hand-over.
func (s *Runs) SetAgentRuns(ep EndpointResolver, status TaskStatus) {
	s.endpoints, s.status = ep, status
}

// attachEndpoint puts the project's endpoint on the lease reply of an auto
// run. None is fine: the runner then uses its host's endpoint, or refuses
// the run before it starts.
func (s *Runs) attachEndpoint(ctx context.Context, r *model.Run, t *taskmodel.Task) {
	if r.Mode != model.ModeAuto || s.endpoints == nil {
		return
	}
	base, key, ok, err := s.endpoints.Resolve(ctx, r.TenantID, r.Owner(), t.ProjectID)
	if err != nil {
		logctx.L(ctx, s.cfg.Log).Error("model endpoint for run", zap.String("run", r.ID.Hex()), zap.Error(err))
		return
	}
	if ok {
		r.EndpointBase, r.EndpointKey = base, key
	}
}

// Handover moves the task of the runner's auto run to review, once: the
// agent may not (its token refuses ready_for_review), the runner does it
// after the branch was delivered, so the report always has the PR.
// A run without commits hands over what its agent reported (see noResult).
func (s *Runs) Handover(ctx context.Context, rn *model.Runner, runID string, noCommits bool) error {
	if s.status == nil {
		return errx.Forbidden("hand-over is not enabled on this hub")
	}
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return err
	}
	if err = runner.CheckLease(ctx, r); err != nil {
		return err
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) || r.Mode != model.ModeAuto {
		return runner.ErrRunNotFound
	}
	if r.HandedOver || r.TakeOverAfter {
		return nil // done, or a person goes on with the session by hand
	}
	review := taskmodel.StatusReview
	// Checkoff: the runner moves it whatever the transition rules say
	// (todo → review when the agent never claimed); the status must exist.
	// HandOverUnreported: the run ended, no person can confirm "scenarios not
	// reported" here, and the 409 would leave the run stuck.
	ctx, cancel, err := admitEffect(ctx, s.cfg.Runs, r)
	if err != nil {
		return err
	}
	defer cancel()
	if noCommits {
		why, werr := s.noResult(ctx, r)
		if werr != nil {
			return werr
		}
		if why != "" {
			return s.endUnhanded(ctx, rn, r, why)
		}
	}
	in := &task.UpdateInput{Status: &review, Checkoff: true, HandOverUnreported: true, HandOverChecked: true, NoCommits: noCommits}
	if _, err := s.status.Update(ctx, r.TaskID.Hex(), in); err != nil {
		var unfixed *task.BackNotFixedError
		if !errors.As(err, &unfixed) {
			return err
		}
		return s.endUnhanded(ctx, rn, r, unfixed.Error()) // a refusal would leave the run stuck
	}
	if _, err := s.cfg.Runs.UpdateByRunner(ctx, rn.TenantID, id, rn.ID, bson.D{{Key: "handedOver", Value: true}}); err != nil {
		return err
	}
	s.changed(r)
	return nil
}

// endUnhanded keeps why the run ended without a move of its task.
func (s *Runs) endUnhanded(ctx context.Context, rn *model.Runner, r *model.Run, why string) error {
	if _, err := s.cfg.Runs.UpdateByRunner(ctx, rn.TenantID, r.ID, rn.ID, bson.D{{Key: reasonField, Value: why}}); err != nil {
		return err
	}
	s.changed(r)
	return nil
}
