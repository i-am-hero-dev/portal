package service

import (
	"context"
	"errors"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
)

// ClearPRHold ends a hold and has the pull request judged again. ofAgent: only a
// hold that an agent set, for an orchestrator run. It returns the pull request as
// it was changed.
func (s *Service) ClearPRHold(ctx context.Context, projectID bson.ObjectID, holdID string, ofAgent bool) (*model.PR, *model.PRHold, error) {
	id, err := bson.ObjectIDFromHex(strings.TrimSpace(holdID))
	if err != nil {
		return nil, nil, delivery.ErrNoHold
	}
	recs, err := s.cfg.Storage.WithHold(ctx, projectID, id)
	if err != nil {
		return nil, nil, err
	}
	if len(recs) == 0 {
		return nil, nil, delivery.ErrNoHold
	}
	// All records of the pull request, also one that never got this hold. First the
	// one of the task that iamhero merges it for: the merge reads that one, and
	// another one may have missed the last events.
	shown, _ := recs[0].FindHold(id)
	all, err := s.recordsOfPR(ctx, projectID, shown.Repo, shown.Number)
	if err != nil {
		return nil, nil, err
	}
	if len(all) > 0 && rank(&all[0], shown.Repo, shown.Number) == 0 {
		recs = all // else its own task is gone: end it where it still shows
	}
	// A copy that could not be saved still shows a hold that is over: clearing it
	// there finishes what was left.
	leftOver := slices.ContainsFunc(recs[1:], func(d model.Delivery) bool {
		_, h := d.FindHold(id)
		return h != nil && h.ClearedAt == nil
	})
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	var refused error // like the other two of the last run of the function
	var pr *model.PR
	var hold *model.PRHold
	clearing := &model.Clearing{ByID: who.ID, ByName: who.Name, OfAgent: ofAgent, At: s.now()}
	err = s.change(ctx, &recs[0], func(d *model.Delivery) bool {
		refused, pr, hold = nil, nil, nil
		why := d.ClearHold(id, clearing)
		if have := d.FindPR(shown.Repo, shown.Number); have != nil {
			pc := *have
			pr = &pc
		}
		switch {
		case errors.Is(why, model.ErrHeldByPerson):
			refused = delivery.ErrHeldByPerson
			return false
		case why != nil && !(errors.Is(why, model.ErrCleared) && leftOver):
			refused = delivery.ErrNoHold
			return false
		}
		p, h := d.FindHold(id)
		pc, hc := *p, *h
		pr, hold = &pc, &hc
		return why == nil
	})
	if err != nil {
		return nil, nil, err
	}
	if refused != nil {
		if pr != nil { // a copy may show what its own task no longer has
			s.copyHolds(ctx, recs[1:], pr)
		}
		return nil, nil, refused
	}
	logctx.L(ctx, s.cfg.Logger).Info("delivery: hold on a pull request cleared", zap.String("repo", pr.Repo), zap.Int("number", pr.Number), zap.String("by", who.ID))
	s.judgeAgain(context.WithoutCancel(ctx), &recs[0], pr)
	s.copyHolds(ctx, recs[1:], pr)
	return pr, hold, nil
}

// copyHolds brings the holds of a pull request to the other records that show it.
// The merge does not read them, so a failure is only logged; the next hold or
// clear of the pull request tries again.
func (s *Service) copyHolds(ctx context.Context, copies []model.Delivery, from *model.PR) {
	ctx = context.WithoutCancel(ctx)
	for i := range copies {
		if err := s.change(ctx, &copies[i], func(d *model.Delivery) bool {
			return d.CopyHolds(from.Repo, from.Number, from.Holds)
		}); err != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("delivery: another task shows an old hold of the pull request", zap.String("task", copies[i].TaskKey), zap.String("repo", from.Repo), zap.Int("number", from.Number), zap.Error(err))
		}
	}
}

// judgeAgain has iamhero look at the pull request of the task again: what kept it
// waiting is gone. A failure is only logged, the next finished check does it too.
func (s *Service) judgeAgain(ctx context.Context, d *model.Delivery, pr *model.PR) {
	if s.autoMerge == nil || pr.State != model.PROpen || pr.HeadSHA == "" || pr.Branch != taskkey.Branch(d.TaskKey) {
		return
	}
	req := delivery.AutoMergeRequest{
		TenantID: tenant.MustGet(ctx), ProjectID: d.ProjectID, TaskID: d.TaskID, TaskKey: d.TaskKey,
		Repo: strings.ToLower(pr.Repo), PR: pr.Number, SHA: pr.HeadSHA,
	}
	if err := s.autoMerge.Again(ctx, req); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: pull request not judged after its hold was cleared", zap.String("task", d.TaskKey), zap.Int("pr", pr.Number), zap.Error(err))
	}
}
