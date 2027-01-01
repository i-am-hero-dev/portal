package service

import (
	"context"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runner/tags"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

const (
	GitAccess = "access"
	GitPush   = "push-token"
	GitPull   = "pull-token"
	GitPR     = "open-pr"
)

// GitOperation identifies work without a runner secret or installation token.
type GitOperation struct {
	LeaseEpoch                        int64 `json:",omitempty"`
	ID, Kind, RunID, Repo, Head, Base string
	TenantID, RunnerName              string
	RunnerID                          bson.ObjectID
	OwnerID                           string `json:",omitempty"` // the runner's
	Again                             bool   `json:",omitempty"` // the second try: the first left no token
}

// Runner is the machine that asked, as far as the operation knows it.
func (in *GitOperation) Runner() *model.Runner {
	return &model.Runner{ID: in.RunnerID, TenantID: in.TenantID, OwnerID: in.OwnerID, Name: in.RunnerName}
}

type GitResult struct {
	StaleEpoch bool
	NoToken    bool // done, but the token is not in the cache
	Code       int
	Reason     string
	Access     *proto.RepoAccess
	Delivery   *proto.Delivery
}

type GitOperations interface {
	Status(context.Context, *GitOperation, bool) (GitResult, bool, error)
}

// GitTokens reads the token that a finished operation left in the cache.
type GitTokens interface {
	GitOperationToken(context.Context, *model.Runner, *GitOperation) (proto.PushToken, error)
}

type cachedGitHub interface {
	CachedToken(context.Context, *ghinstall.Use, string, string, bool) (string, time.Time, error)
}

// NewDeliveryRuns builds only the delivery service dependencies used by the waiter.
func NewDeliveryRuns(runs runner.RunStorage, tasks Tasks, links TaskLinks, routes tags.RouteLister,
	active RunnerCheck, app AppGitHub, log *zap.Logger) *Runs {
	return &Runs{cfg: RunConfig{Runs: runs, Tasks: tasks, Log: log}, links: links, repoRoutes: routes,
		runners: active, app: app, timeFn: utc.DefaultTimeFn()}
}

// RunGitOperation performs remote work. Token results stay in the encrypted
// shared cache. No installation credential is returned to Temporal.
func (s *Runs) RunGitOperation(ctx context.Context, in *GitOperation) (GitResult, error) {
	ctx = proto.WithLeaseEpoch(ctx, in.LeaseEpoch)
	rn := in.Runner()
	if err := s.stillActive(ctx, rn); err != nil {
		return GitResult{}, err
	}
	switch in.Kind {
	case GitAccess:
		app, reason := s.AppAccess(ctx, rn, in.Repo)
		return GitResult{Access: &proto.RepoAccess{App: app, Reason: reason}}, nil
	case GitPush, GitPull:
		_, _, err := s.appToken(ctx, rn, in.RunID, in.Repo, in.Kind == GitPush)
		if err == nil {
			_, err = s.GitOperationToken(ctx, rn, in)
		}
		return GitResult{}, err
	case GitPR:
		d, err := s.OpenPR(ctx, rn, in.RunID, in.Repo, in.Head, in.Base)
		if err != nil {
			return GitResult{}, err
		}
		return GitResult{Delivery: &proto.Delivery{Repo: d.Repo, Branch: d.Branch, By: d.By, PRURL: d.PRURL, PRNumber: d.PRNumber}}, nil
	default:
		return GitResult{}, errx.Validation("invalid Git operation")
	}
}

func (s *Runs) GitOperationToken(ctx context.Context, rn *model.Runner, in *GitOperation) (proto.PushToken, error) {
	cached, ok := s.app.(cachedGitHub)
	if !ok {
		return proto.PushToken{}, errx.Conflict("shared GitHub token cache is unavailable")
	}
	project, err := s.checkTokenRepo(ctx, rn, in.RunID, in.Repo, in.Kind == GitPush)
	if err != nil {
		return proto.PushToken{}, err
	}
	owner, name, _ := strings.Cut(in.Repo, "/")
	token, expiry, err := cached.CachedToken(ctx, gitUse(rn, project), owner, name, in.Kind == GitPush)
	if err != nil {
		return proto.PushToken{}, err
	}
	if _, err = s.tokenTask(ctx, rn, in.RunID, in.Repo, in.Kind == GitPush); err != nil {
		return proto.PushToken{}, err
	}
	return proto.PushToken{Token: token, ExpiresAt: expiry.UTC().Format(time.RFC3339)}, nil
}

// checkTokenRepo returns the project the run's token will be used in.
func (s *Runs) checkTokenRepo(ctx context.Context, rn *model.Runner, runID, repo string, write bool) (bson.ObjectID, error) {
	task, err := s.tokenTask(ctx, rn, runID, repo, write)
	if err != nil {
		return bson.NilObjectID, err
	}
	t, err := s.cfg.Tasks.GetByID(ctx, task.Hex())
	if err != nil {
		return bson.NilObjectID, err
	}
	// The repo may have left the project since the run started: no token then.
	if err := s.checkRepos(ctx, t, []string{repo}); err != nil {
		return bson.NilObjectID, errx.Forbidden(err.Error())
	}
	return t.ProjectID, nil
}
