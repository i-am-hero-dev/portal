// Package apps — hub_domains_tasktier.go wires the task tier sets: the
// storage, the resolver that reads .iamhero/tier.yaml through the GitHub App,
// and the push hook that makes the next resolve re-read it.
package apps

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/evals"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/delivery"
	githubapp "iamhero.dev/internal/github"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/internal/tasktier"
	tiersvc "iamhero.dev/internal/tasktier/service"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/tiercalib"
	"iamhero.dev/internal/tierdiff"
	"iamhero.dev/internal/tierpredict"
	"iamhero.dev/pkg/mg"
)

// wireTaskTier builds the tier service. Without the GitHub App key the repo
// level is skipped (the service gets no Files), so sets still resolve from the
// project and the user.
func wireTaskTier(ctx context.Context, ses *mg.Session, cfg *config.Config, installs githubapp.Installations, log *zap.Logger) (*tiersvc.Service, error) {
	var files tasktier.Files
	if cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != "" && installs != nil {
		app, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
		if err != nil {
			log.Error("task tiers: github app client, repo tier.yaml is not read", zap.Error(err))
		} else {
			files = githubapp.TierFiles{App: app}
		}
	} else {
		log.Info("task tiers: no github app key, repo tier.yaml is not read")
	}
	return tierwire.Build(ctx, ses, files, log)
}

// tierPushSink wraps the webhook sink: a push to a repo's default branch also
// tells the tier service that tier.yaml may have changed. The inner sink does
// its work first and its error is the one returned; a failed invalidation is
// only logged, because the 10-minute TTL catches up anyway.
type tierPushSink struct {
	githubapp.Sink
	tiers *tiersvc.Service
	log   *zap.Logger
}

func (s tierPushSink) Push(ctx context.Context, p delivery.Push) error {
	if err := s.Sink.Push(ctx, p); err != nil {
		return err
	}
	if p.Ref == "refs/heads/"+p.DefaultBranch && !p.Deleted {
		if err := s.tiers.RepoPushed(ctx, p.Repo); err != nil {
			s.log.Warn("tier file cache invalidation failed", zap.String("repo", p.Repo), zap.Error(err))
		}
	}
	return nil
}

// hookTaskTier connects the task service to the tier gates: the close gate
// (only a person closes a task whose tier asks for one, or is not known yet)
// and the review hook that starts the read of the actual tier. The hook is set
// only where the read can run: it needs the Temporal client, and the waiter's
// workflow is registered only with the GitHub App key. Without them nothing is
// marked pending, so no task is locked by a read that would never finish.
func hookTaskTier(tasks *tasksvc.TaskService, tiers *tiersvc.Service, tc client.Client, ses *mg.Session, cfg *config.Config, log *zap.Logger) (predictor *tierpredict.Starter) {
	tasks.SetCloseGate(tiers)
	predictor = hookTierPredict(tasks, tiers, tc, ses, cfg, log)
	hookTaskReview(tasks, tc, ses, cfg, log)
	switch {
	case tc == nil:
		log.Info("task tier: no Temporal client, the actual tier is not recorded at review")
	case cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "":
		log.Info("task tier: no GitHub App key, the actual tier is not recorded at review")
	default:
		tasks.SetReviewHook(tierdiff.NewStarter(tc, cfg.Temporal.TaskQueue, tiers).WithLogger(log))
	}
	return predictor
}

// hookTierPredict connects the task service to the tier prediction: a new
// task starts a prediction (only with TIER_PREDICT_ENABLED), and the owner's
// answer to a split proposal creates the subtasks. The answer hook is set
// whether or not the switch is on, so a proposal made earlier can still be
// accepted after the switch is turned off. It returns the starter only when
// the switch is on: the task page then offers "predict again".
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
	starter := tierpredict.NewStarter(tc, cfg.Temporal.TaskQueue, tiers, store, log.Named("tierpredict")).WithTasks(tasks)
	tasks.SetAnswerHook(starter)
	if !cfg.LLM.TierPredict {
		return nil // no button either: nothing would be predicted
	}
	tasks.AddCreateHook(starter)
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
