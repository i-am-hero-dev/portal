package main

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/event"
	githubapp "iamhero.dev/internal/github"
	projectmodel "iamhero.dev/internal/project/model"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/release/refresh"
	releasesvc "iamhero.dev/internal/release/service"
	releasestore "iamhero.dev/internal/release/storage"
	taskstore "iamhero.dev/internal/task/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/version"
)

// registerRelease registers the background reads of released branches and their
// hourly schedule. Like auto-merge, whose GitHub client it uses, it is off
// without the GitHub App key.
func registerRelease(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, app *githubapp.AppClient, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) error {
	lines := releasestore.NewLines(ses)
	api := githubapp.ReleaseAPI{App: app, CIApps: cfg.GitHubApp.CI.List()}
	tags, err := newTags(cfg, ses, api, projects, log)
	if err != nil {
		return err
	}
	tests, err := newTests(cfg, ses, api, projects, log)
	if err != nil {
		return err
	}
	heads, err := newCandidates(ses, projects, log)
	if err != nil {
		return err
	}
	refresh.Register(w, &refresh.Activity{
		Lines: lines, All: lines, GitHub: api, Heads: heads, Tags: tags, Tests: tests, Logs: api, Steps: releasestore.NewSteps(ses),
		Projects: projectKeys{projects}, Start: refresh.NewStarter(tc, cfg.Temporal.TaskQueue).Start, Changed: refresh.Announce(pub, log), Log: log.Named("release"),
	})
	log.Info("release read workflows registered")
	return refresh.EnsureSchedule(ctx, tc, cfg.Temporal.TaskQueue)
}

// newTags tags release candidates; nil = no repo is tagged.
func newTags(cfg *config.Config, ses *mg.Session, api githubapp.ReleaseAPI, projects *projectstore.MongoStorage, log *zap.Logger) (*refresh.Tags, error) {
	repos := cfg.GitHubApp.TagRepoList()
	if len(repos) == 0 {
		return nil, nil //nolint:nilnil // nil is "off" for refresh.Activity
	}
	svc, err := newCandidates(ses, projects, log)
	if err != nil {
		return nil, err
	}
	return &refresh.Tags{Repos: repos, Candidates: svc, Steps: releasestore.NewSteps(ses), GitHub: api}, nil
}

// newTests starts the tests of commits that wait only for them; nil = never.
func newTests(cfg *config.Config, ses *mg.Session, api githubapp.ReleaseAPI, projects *projectstore.MongoStorage, log *zap.Logger) (*refresh.Tests, error) {
	workflows, err := cfg.GitHubApp.TestWorkflowOf()
	if err != nil {
		return nil, err
	}
	if len(workflows) == 0 {
		return nil, nil //nolint:nilnil // nil is "off" for refresh.Activity
	}
	svc, err := newCandidates(ses, projects, log)
	if err != nil {
		return nil, err
	}
	return &refresh.Tests{Workflows: workflows, Candidates: svc, Steps: releasestore.NewSteps(ses), GitHub: api}, nil
}

// newCandidates says which commit of a project may ship, for tags, tests and the
// heartbeat of an orchestrator.
func newCandidates(ses *mg.Session, projects *projectstore.MongoStorage, log *zap.Logger) (*releasesvc.Service, error) {
	lines := releasestore.NewLines(ses)
	svc, err := releasesvc.New(&releasesvc.Config{
		Lines: lines, All: lines, Marks: releasestore.NewMarks(ses), Tasks: taskstore.NewMongoStorage(ses, log), Verdicts: taskstore.NewCommentMongoStorage(ses, log),
		Deliveries: deliverystore.New(ses), Uses: tierwire.NewRepoUses(ses, projects), Repos: tierwire.ConfirmedRepos(ses), Logger: log.Named("release"),
	}, version.Source)
	if err != nil {
		return nil, fmt.Errorf("release candidates: %w", err)
	}
	return svc, nil
}

// readAfterVerdict has the branch of a repo that iamhero tags or tests read after a
// review verdict that the waiter posts. The hub does the same for all others.
func readAfterVerdict(ses *mg.Session, tc client.Client, cfg *config.Config, pub event.Publisher, log *zap.Logger) event.Publisher {
	v := &refresh.Verdicts{
		Repos: cfg.GitHubApp.VerdictRepos(), Lines: releasestore.NewLines(ses),
		Start: refresh.NewStarter(tc, cfg.Temporal.TaskQueue).Start, Log: log.Named("release"),
	}
	return v.Publisher(pub)
}

// projectKeys names a project of the tenant in ctx; a deleted one is not found,
// so its repo is not read any more.
type projectKeys struct {
	store interface {
		FindByID(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error)
	}
}

func (p projectKeys) ProjectKey(ctx context.Context, id bson.ObjectID) (string, error) {
	pr, err := p.store.FindByID(ctx, id)
	if err != nil {
		return "", err
	}
	if pr.DeletedAt != nil {
		return "", errx.NotFound("the project was deleted")
	}
	return pr.Key, nil
}
