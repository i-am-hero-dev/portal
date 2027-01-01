// Package apps — hub_domains_tasktier.go wires the task tier sets: the
// storage, the resolver over the stored reads of .iamhero/tier.yaml, and the
// hooks that have the waiter read the file again.
package apps

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/evals"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/delivery"
	deliverysvc "iamhero.dev/internal/delivery/service"
	deliverystore "iamhero.dev/internal/delivery/storage"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/prheads"
	"iamhero.dev/internal/reaction"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tiersvc "iamhero.dev/internal/tasktier/service"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/tiercalib"
	"iamhero.dev/internal/tierdiff"
	"iamhero.dev/internal/tierpredict"
	"iamhero.dev/internal/tierrefresh"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
)

// wireTaskTier builds the tier service. It answers from what is stored: the
// waiter reads the repo files. Without the GitHub App key nobody does, and sets
// resolve from the project and the user.
func wireTaskTier(ctx context.Context, ses *mg.Session, tc client.Client, cfg *config.Config, log *zap.Logger) (*tiersvc.Service, error) {
	repoFiles := cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != ""
	if !repoFiles {
		log.Info("task tiers: no github app key, repo tier.yaml is not read")
	}
	tiers, err := tierwire.Build(ctx, ses, repoFiles, log)
	if err == nil && mergesPRs(tc, cfg) {
		tiers.OnChanged(tierLabels(tc, cfg).Told(log.Named("tierlabel")))
	}
	return tiers, err
}

// repoPushNotes notes that a repo's default branch moved.
type repoPushNotes interface {
	RepoPushed(ctx context.Context, repo, sha string) error
}

// tierPushSink wraps the webhook sink: a push to a repo's default branch also
// notes on the stored tier.yaml reads that they are behind, and starts the
// workflow that reads the file again. The inner sink does its work first and its
// error is the one returned; a failure here is only logged, because the
// daily refresh catches up.
type tierPushSink struct {
	githubapp.Sink
	tiers   repoPushNotes
	refresh func(ctx context.Context, repo string) error // nil = nothing runs it
	log     *zap.Logger
}

// newTierPushSink starts refreshes only where the waiter runs them: with the
// Temporal client and the GitHub App key.
func newTierPushSink(inner githubapp.Sink, tiers *tiersvc.Service, tc client.Client, cfg *config.Config, log *zap.Logger) tierPushSink {
	s := tierPushSink{Sink: inner, tiers: tiers, log: log}
	if refreshRuns(tc, cfg) {
		s.refresh = tierrefresh.NewStarter(tc, cfg.Temporal.TaskQueue).Start
	}
	return s
}

// refreshRuns: the waiter runs the refresh workflows only with the GitHub App key.
func refreshRuns(tc client.Client, cfg *config.Config) bool {
	return tc != nil && cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != ""
}

// repoRoutes and tickedRepos are the two sides of hookRepoChange: the repo rules
// of the projects, and the members' GitHub ticks.
type repoRoutes interface {
	OnRepoLeaves(f func(ctx context.Context, projectID bson.ObjectID, remote string) error)
	OnRepoChange(f func(ctx context.Context, projectID bson.ObjectID))
}

type tickedRepos interface {
	RepoLeaves(ctx context.Context, projectID bson.ObjectID, remote string) error
	OnRepoChange(f func(ctx context.Context, projectID bson.ObjectID))
}

// hookRepoChange has the members' GitHub ticks for a repo go with it when it
// leaves a project, and the tier file read again when a project gets another
// repo, by its repo list or its default repo.
func hookRepoChange(routes repoRoutes, defaults tickedRepos, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) {
	routes.OnRepoLeaves(defaults.RepoLeaves)
	if !refreshRuns(tc, cfg) {
		return
	}
	change := tierrefresh.NewRepoChange(tierwire.ProjectRepos(ses), tierrefresh.NewStarter(tc, cfg.Temporal.TaskQueue).Start, log.Named("tierrefresh"))
	routes.OnRepoChange(change.Project)
	defaults.OnRepoChange(change.Project)
}

func (s tierPushSink) Push(ctx context.Context, p *delivery.Push) error {
	if err := s.Sink.Push(ctx, p); err != nil {
		return err
	}
	if p.Ref != "refs/heads/"+p.DefaultBranch || p.Deleted {
		return nil
	}
	// First the note, then the start: the read that follows must see it.
	if err := s.tiers.RepoPushed(ctx, p.Repo, p.After); err != nil {
		logctx.L(ctx, s.log).Warn("push not noted for the tier file", zap.String("repo", p.Repo), zap.Error(err))
	}
	if s.refresh != nil {
		if err := s.refresh(ctx, p.Repo); err != nil {
			logctx.L(ctx, s.log).Warn("tier refresh not started", zap.String("repo", p.Repo), zap.Error(err))
		}
	}
	return nil
}

// hookTaskTier connects the task service to the tier gates: the close gate
// (only a person closes a task whose tier asks for one, or is not known yet)
// and the review hook that starts the read of the actual tier. A push to the pull
// request of a task in review does the same for the new commit. The hook is set
// only where the read can run: it needs the Temporal client, and the waiter's
// workflow is registered only with the GitHub App key. Without them nothing is
// marked pending, so no task is locked by a read that would never finish.
func hookTaskTier(tasks *tasksvc.TaskService, deliveries *deliverysvc.Service, tiers *tiersvc.Service, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) (predictor *tierpredict.Starter) {
	tasks.SetCloseGate(tiers)
	predictor = hookTierPredict(tasks, tiers, tc, ses, cfg, log)
	hookTaskReview(tasks, tc, ses, cfg, log)
	hookQuestionTriage(tasks, tc, cfg, log)
	hookPublish(tasks, tc, ses, cfg, log)
	switch {
	case tc == nil:
		log.Info("task tier: no Temporal client, the actual tier is not recorded at review")
	case cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "":
		log.Info("task tier: no GitHub App key, the actual tier is not recorded at review")
	default:
		start := &reaction.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue, Ask: testtrain.Asker(ses, cfg.TestTrain.On)}
		tasks.SetReviewHook(reaction.Hook{Next: tierdiff.NewStarter(tc, cfg.Temporal.TaskQueue, tiers).WithLogger(log), Start: start})
		deliveries.SetPushedWork(start)
		deliveries.SetLiveHeads(&reaction.PushNote{
			Next: &prheads.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}, Records: deliverystore.New(ses), Tasks: taskstore.NewMongoStorage(ses, log), Ask: start.Ask,
		})
	}
	return predictor
}

// hookTierPredict connects the task service to the tier prediction: a new
// task and an edit right after it start a prediction, only with
// TIER_PREDICT_ENABLED. It returns the starter only when the switch is on: the
// task page then offers "predict again".
func hookTierPredict(tasks *tasksvc.TaskService, tiers *tiersvc.Service, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) *tierpredict.Starter {
	if tc == nil {
		log.Info("tier prediction: no Temporal client, nothing is predicted")
		return nil
	}
	store := tierpredict.NewMongoStore(ses)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.EnsureIndexes(ctx); err != nil {
		log.Error("tier prediction: indexes, nothing is predicted", zap.Error(err))
		return nil
	}
	starter := tierpredict.NewStarter(tc, cfg.Temporal.TaskQueue, tiers, store, log.Named("tierpredict")).WithRepoReason(tierwire.WhyNoRepo(ses))
	if !cfg.LLM.TierPredict {
		return nil // no button either: nothing would be predicted
	}
	tasks.AddCreateHook(starter)
	tasks.SetContentHook(starter)
	return starter
}

// wireTierCalibration builds the calibration page's service. The owner's tier
// labels (evals/) are attached only when TIER_LABELS_TENANT_ID names the tenant
// they belong to: the file names tasks by key and keys repeat across tenants.
func wireTierCalibration(cfg *config.Config, tasks *tasksvc.TaskService, projects tiercalib.ProjectReader, ses *mg.Session, log *zap.Logger) *tiercalib.Service {
	svc := &tiercalib.Service{Tasks: tasks, Runs: tierpredict.NewMongoStore(ses)}
	if cfg.LLM.TierLabelsTenant == "" {
		log.Info("tier labels off: TIER_LABELS_TENANT_ID is not set")
		return svc
	}
	labels, err := tiercalib.NewFileLabels(evals.TierLabels, cfg.LLM.TierLabelsTenant, projects)
	if err != nil {
		// A broken embedded file is a build problem; the page still works without labels.
		log.Error("tier labels not loaded", zap.Error(err))
		return svc
	}
	svc.Labels = labels
	return svc
}
