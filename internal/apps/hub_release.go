package apps

import (
	"context"
	"fmt"

	"github.com/gofiber/fiber/v3"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/delivery"
	deliveryhandlers "iamhero.dev/internal/delivery/handlers"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/release/refresh"
	releasesvc "iamhero.dev/internal/release/service"
	releasestore "iamhero.dev/internal/release/storage"
	taskstore "iamhero.dev/internal/task/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/version"
)

// wireRelease builds the release candidate service. It answers from what is
// stored; the waiter reads GitHub, only with the GitHub App key.
func wireRelease(ctx context.Context, ses *mg.Session, tc client.Client, cfg *config.Config, tasks *taskstore.MongoStorage, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (*releasesvc.Service, error) {
	lines := releasestore.NewLines(ses)
	if err := lines.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	marks := releasestore.NewMarks(ses)
	if err := marks.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	steps := releasestore.NewSteps(ses)
	if err := steps.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	c := &releasesvc.Config{
		Steps: steps,
		Lines: lines, All: lines, Marks: marks, Tasks: tasks, Verdicts: taskstore.NewCommentMongoStorage(ses, log),
		Deliveries: deliverystore.New(ses), Uses: tierwire.NewRepoUses(ses, projects), Repos: tierwire.ConfirmedRepos(ses), Changed: refresh.Announce(pub, log), Logger: log.Named("release"),
	}
	if refreshRuns(tc, cfg) {
		start := refresh.NewStarter(tc, cfg.Temporal.TaskQueue)
		c.Refresh, c.RefreshLater, c.ReadLog = start.Start, start.Later(c.Logger), start.ReadLog
	}
	svc, err := releasesvc.New(c, version.Source)
	if err != nil {
		return nil, fmt.Errorf("init releases: %w", err)
	}
	return svc, nil
}

// readAfterVerdict has the branch of a repo that iamhero tags or tests read after a
// review verdict. The waiter does the same for the reviews it posts.
func readAfterVerdict(ses *mg.Session, tc client.Client, cfg *config.Config, pub event.Publisher, log *zap.Logger) event.Publisher {
	if !refreshRuns(tc, cfg) {
		return pub
	}
	v := &refresh.Verdicts{
		Repos: cfg.GitHubApp.VerdictRepos(), Lines: releasestore.NewLines(ses),
		Start: refresh.NewStarter(tc, cfg.Temporal.TaskQueue).Start, Log: log.Named("release"),
	}
	return v.Publisher(pub)
}

// repoSkips says why a deploy is not the production of a project with its repo.
func repoSkips(ses *mg.Session, projects *projectstore.MongoStorage, log *zap.Logger) deliveryhandlers.Skipped {
	return skipsOrWhyNot(tierwire.NewRepoUses(ses, projects).Skipped, log)
}

// skipsOrWhyNot turns a failed read into a line of the answer.
func skipsOrWhyNot(read func(ctx context.Context, repo string) ([]string, error), log *zap.Logger) deliveryhandlers.Skipped {
	return func(ctx context.Context, repo string) []string {
		out, err := read(ctx, repo)
		if err != nil {
			logctx.L(ctx, log).Warn("release: skipped projects not read", zap.String("repo", repo), zap.Error(err))
			return []string{"could not read which projects have " + repo + " and did not take it"}
		}
		return out
	}
}

// wireReleaseWebhook builds the release service and mounts the GitHub App
// webhook, whose events it sees after sink did.
func wireReleaseWebhook(ctx context.Context, app *fiber.App, ses *mg.Session, tc client.Client, cfg *config.Config, tasks *taskstore.MongoStorage, projects *projectstore.MongoStorage, sink githubapp.Sink, pub event.Publisher, log *zap.Logger) (*releasesvc.Service, error) {
	svc, err := wireRelease(ctx, ses, tc, cfg, tasks, projects, pub, log)
	if err != nil {
		return nil, err
	}
	githubapp.NewWebhook(cfg.GitHubApp.WebhookSecret, releaseSink{Sink: sink, releases: svc}, log).Register(app) // signature is the auth
	return svc, nil
}

// releaseSink wraps the webhook sink: a push to the default branch of a released
// repo, a pull request merged into it, and a finished required check of one of its commits, have the branch read again.
// The inner sink does its work first and its error is the one returned; the event
// is used even then, for GitHub does not send it again.
type releaseSink struct {
	githubapp.Sink
	releases releaseEvents
}

// releaseEvents is what the sink tells the release service.
type releaseEvents interface {
	Pushed(ctx context.Context, repo, head string)
	Merged(ctx context.Context, repo, sha string)
	Checked(ctx context.Context, repo, sha, check string)
}

func (s releaseSink) Push(ctx context.Context, p *delivery.Push) error {
	err := s.Sink.Push(ctx, p)
	if p.Ref == "refs/heads/"+p.DefaultBranch && !p.Deleted {
		s.releases.Pushed(ctx, p.Repo, p.After)
	}
	return err
}

// PullRequest has the branch read after a merge into it was recorded.
func (s releaseSink) PullRequest(ctx context.Context, pr *delivery.PullRequest) error {
	err := s.Sink.PullRequest(ctx, pr)
	if pr.Merged && pr.MergeSHA != "" && pr.BaseBranch == pr.DefaultBranch {
		s.releases.Merged(ctx, pr.Repo, pr.MergeSHA)
	}
	return err
}

func (s releaseSink) CheckRun(ctx context.Context, cr delivery.CheckRun) error { //nolint:gocritic // the Sink interface passes the run by value
	err := s.Sink.CheckRun(ctx, cr)
	s.releases.Checked(ctx, cr.Repo, cr.SHA, cr.Name)
	return err
}
