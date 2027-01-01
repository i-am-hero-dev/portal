package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// SetPRHeads has CheckHead ask h; without it, on a hub that has no GitHub App, the
// record alone decides.
func (s *Service) SetPRHeads(h delivery.PRHeads) { s.prHeads = h }

// headTimeout bounds the call that a start of a review waits for.
const headTimeout = 10 * time.Second

// CheckHead refuses while GitHub has another last commit, state or base of pr, a
// pull request of the task taskID as recorded, and has the record put right then. The
// record follows events that come late, twice or not at all, so what must be about the
// last commit asks here right before it starts. A pull request that cannot be read is
// refused too.
func (s *Service) CheckHead(ctx context.Context, taskID bson.ObjectID, pr *model.PR) error {
	if s.prHeads == nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, headTimeout)
	defer cancel()
	live, err := s.prHeads.Head(cctx, tenant.MustGet(ctx), pr.Repo, pr.Number)
	switch {
	case errors.Is(err, delivery.ErrNoAccess):
		return errx.Conflict(fmt.Sprintf("iamhero cannot read pull request #%d in %s, so it does not know its last commit: check that GitHub is still connected in iamhero and that its GitHub App may read the repo", pr.Number, pr.Repo))
	case err != nil:
		logctx.L(ctx, s.cfg.Logger).Warn("delivery: the last commit of a pull request is not read", zap.String("repo", pr.Repo), zap.Int("number", pr.Number), zap.Error(err))
		return errx.Conflict(fmt.Sprintf("GitHub did not answer which commit is the last one of pull request #%d in %s: try again in a minute", pr.Number, pr.Repo))
	case live == pr.Live():
		return nil
	}
	if s.liveHeads != nil {
		if err = s.liveHeads.Read(ctx, taskID, pr.Repo); err != nil {
			return fmt.Errorf("have pull request #%d read: %w", pr.Number, err)
		}
	}
	return errx.Conflict(fmt.Sprintf("pull request #%d in %s has just changed, and iamhero does not know its last commit or its base for sure: try again in a minute", pr.Number, pr.Repo))
}

// Whose is delivery.Whose on the records of the service.
func (s *Service) Whose(ctx context.Context, taskID bson.ObjectID, reported []string, sha string) (delivery.Belongs, error) {
	return delivery.Whose(ctx, s.cfg.Storage, taskID, reported, sha)
}
