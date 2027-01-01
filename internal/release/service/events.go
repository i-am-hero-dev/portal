package service

import (
	"context"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/logctx"
)

// Pushed remembers the new head of a released repo's default branch and has the
// branch read again.
func (s *Service) Pushed(ctx context.Context, repo, head string) {
	repo = strings.ToLower(repo)
	released, err := s.cfg.All.AddHead(ctx, repo, head)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("release: push not used", zap.String("repo", repo), zap.Error(err))
		return
	}
	if released {
		s.refresh(ctx, repo)
	}
}

// Merged has the branch read again when a pull request made sha on it: only from
// then on is it known whose work the commit is and which ok it has. The push of
// the same commit may have come, and been read, before.
func (s *Service) Merged(ctx context.Context, repo, sha string) { s.Pushed(ctx, repo, sha) }

// Checked reads the branch again when a required check of one of its commits
// finished.
func (s *Service) Checked(ctx context.Context, repo, sha, check string) {
	repo = strings.ToLower(repo)
	awaited, err := s.cfg.All.CheckFinished(ctx, repo, sha, check)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("release: check run not used", zap.String("repo", repo), zap.Error(err))
		return
	}
	if awaited {
		s.refresh(ctx, repo)
	}
}

// inAreas: a token that is limited to some areas neither sees nor changes the
// projects of others.
func inAreas(ctx context.Context, projectID bson.ObjectID) bool {
	sc := areascope.From(ctx)
	return sc == nil || slices.Contains(sc.ProjectIDs, projectID)
}
