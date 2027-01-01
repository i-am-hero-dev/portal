package service

import (
	"context"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
)

// openOf are the chosen sessions that are known to be open in the project now. One that
// ended stays in the settings, and a run would give it tasks.
func (s *Service) openOf(ctx context.Context, set *model.Settings) *chosen {
	ctx = actor.WithOwner(ctx, set.OwnerID)
	read := func(ids []string, ask func(context.Context, bson.ObjectID, []string) ([]string, error)) known {
		open, err := ask(ctx, set.ProjectID, ids)
		if err != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("orchestrator: not known which chosen sessions are open", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
		}
		return known{open: open, unread: err != nil}
	}
	reviewAsk := s.stillOpen
	if s.cfg.HandOuts != nil {
		reviewAsk = s.cfg.HandOuts.OpenReviewers
	}
	out := &chosen{tasks: read(set.Sessions, s.stillOpen), reviews: read(set.Reviewers, reviewAsk)}
	if s.cfg.HandOuts != nil && len(set.Reviewers) > 0 {
		may, err := s.cfg.HandOuts.MayReview(ctx, set.Reviewers)
		out.noneMay = err == nil && len(may) == 0
	}
	return out
}

func (s *Service) stillOpen(ctx context.Context, projectID bson.ObjectID, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if s.cfg.HandOuts != nil {
		return s.cfg.HandOuts.Open(ctx, projectID, ids)
	}
	open, err := s.awake(ctx, projectID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id string) bool {
		return !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id })
	}), nil
}
