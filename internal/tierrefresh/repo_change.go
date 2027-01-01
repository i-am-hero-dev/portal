package tierrefresh

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
)

// startLimit bounds the start inside a request when Temporal does not answer.
const startLimit = 2 * time.Second

// RepoChange starts a refresh when a project may have got another repo: its
// default repo was set, or a repo was confirmed or removed.
type RepoChange struct {
	repos tasktier.ProjectRepos
	start func(ctx context.Context, repo string) error
	log   *zap.Logger
}

// NewRepoChange creates the hook; start is Starter.Start.
func NewRepoChange(repos tasktier.ProjectRepos, start func(ctx context.Context, repo string) error, log *zap.Logger) *RepoChange {
	return &RepoChange{repos: repos, start: start, log: log}
}

// Project starts the refresh of the repo that the project of ctx's tenant uses
// now, none when it uses none. It is called after the change is stored and
// never asks GitHub. A failure is only logged: the change stands, and the daily
// refresh catches up.
func (c *RepoChange) Project(ctx context.Context, projectID bson.ObjectID) {
	log := logctx.L(ctx, c.log).With(zap.String("project_id", projectID.Hex()))
	ctx, cancel := context.WithTimeout(ctx, startLimit)
	defer cancel()
	repo, err := c.repos.ProjectRepo(ctx, projectID)
	if err != nil {
		log.Warn("tier refresh not started: project repo", zap.Error(err))
		return
	}
	if repo == "" {
		return
	}
	if err := c.start(ctx, repo); err != nil {
		log.Warn("tier refresh not started", zap.String("repo", repo), zap.Error(err))
	}
}
