package main

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	githubapp "iamhero.dev/internal/github"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/llm"
	anthropicclient "iamhero.dev/internal/llm/anthropic"
	"iamhero.dev/internal/project"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/secscan"
	scansvc "iamhero.dev/internal/secscan/service"
	scanstore "iamhero.dev/internal/secscan/storage"
	scantasks "iamhero.dev/internal/secscan/tasks"
	scantemporal "iamhero.dev/internal/secscan/temporal"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// registerScans registers the security scans of the projects and the sweep that starts
// them. Like auto-merge, whose GitHub client it uses, it is off without the GitHub App key.
func registerScans(ctx context.Context, w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, app *githubapp.AppClient, projects *projectstore.MongoStorage, budget runnersvc.ReviewBudget, pub event.Publisher, filer *scantasks.Filer, log *zap.Logger) error {
	keys, err := cfg.Encrypt.Keyring()
	if err != nil {
		return fmt.Errorf("security scans: the ids of hidden paths need a sealed key: %w", err)
	}
	store := scanstore.New(ses)
	if err = store.EnsureIndexes(ctx); err != nil {
		return err
	}
	reports, err := newScanReports(ctx, ses, projects, pub, log)
	if err != nil {
		return fmt.Errorf("security scans: %w", err)
	}
	scanner := &scansvc.Scanner{
		Store: store, GitHub: githubapp.ScanAPI{App: app}, Repos: tierwire.ConfirmedRepos(ses), Now: utc.Now,
		Alive: func(ctx context.Context, projectID bson.ObjectID) error {
			_, err := projectKeys{projects}.ProjectKey(ctx, projectID)
			return err
		},
		Changed: scanEnded(pub, log), Reports: reports, PageURL: scannedPage(cfg.App.BaseURL), Logger: log, Keys: keys, CanAsk: cfg.LLM.AnthropicKey != "",
	}
	if err = scanner.ResealKeys(ctx); err != nil { // those scans still work while the old key is known
		log.Error("security scans: the keys of some projects are not sealed with the current encryption key; keep or restore the old one", zap.Error(err))
	}
	filer.Store = store
	holder, err := scanHolds(cfg, tc, ses, projects, pub, store, scanner.GitHub, log)
	if err != nil {
		return fmt.Errorf("security scans: %w", err)
	}
	teller, err := scanTeller(ses, projects, store, pub, log)
	if err != nil {
		return fmt.Errorf("security scans: %w", err)
	}
	scantemporal.Register(w, &scantemporal.Activities{Teller: teller, Scanner: scanner, Reader: scanReader(cfg, ses, app, scanner, store, budget, log), Filer: filer, Holds: holder, Temporal: tc, Queue: cfg.Temporal.TaskQueue})
	if err = scantemporal.EnsureSchedule(ctx, tc, cfg.Temporal.TaskQueue); err != nil {
		return fmt.Errorf("security scans: %w", err)
	}
	log.Info("security scan workflows registered")
	return nil
}

// scanTeller writes on a finding's task through the comment service, which sends its events.
func scanTeller(ses *mg.Session, projects *projectstore.MongoStorage, store *scanstore.Mongo, pub event.Publisher, log *zap.Logger) (*scantasks.Teller, error) {
	found, notes := taskstore.NewMongoStorage(ses, log), taskstore.NewCommentMongoStorage(ses, log)
	svc, err := tasksvc.NewCommentService(tasksvc.CommentConfig{Storage: notes, TaskStorage: found, Publisher: pub, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("comment service: %w", err)
	}
	return &scantasks.Teller{Store: store, Tasks: found, Notes: svc, Said: notes, Log: log.Named("secscan.tell"), Alive: func(ctx context.Context, projectID bson.ObjectID) error {
		_, err := projectKeys{projects}.ProjectKey(ctx, projectID)
		return err
	}}, nil
}

// scanReader is nil without the key of the models. A question is sent once per call: each one
// is counted, and Temporal repeats the step.
func scanReader(cfg *config.Config, ses *mg.Session, app *githubapp.AppClient, scanner *scansvc.Scanner, store *scanstore.Mongo, budget runnersvc.ReviewBudget, log *zap.Logger) *scansvc.Reader {
	if !scanner.CanAsk {
		return nil
	}
	models := reactionwire.CommitModels(ses, githubapp.CommitFinder{App: app}, log)
	return &scansvc.Reader{
		Scanner: scanner, Reads: store, Pick: reaction.IndependentClaude, MayRead: budget.MayReview,
		LLM: llm.NewLogged(anthropicclient.NewSingleTry(cfg.LLM.AnthropicKey, log), "anthropic", log),
		Authors: func(ctx context.Context, repo, sha string) ([]string, error) {
			wrote, err := models.Wrote(ctx, repo, sha)
			if errors.Is(err, reaction.ErrAuthorUnknown) {
				return nil, secscan.ErrAuthorUnknown
			}
			return wrote, err
		},
	}
}

// scanEnded wakes the open pages of the project; a lost event only delays a page.
func scanEnded(pub event.Publisher, log *zap.Logger) func(context.Context, bson.ObjectID) {
	return func(ctx context.Context, projectID bson.ObjectID) {
		e, err := eventmodel.NewEvent(live.ScanChangedTopic, tenant.MustGet(ctx), "security-scan", map[string]string{"projectID": projectID.Hex()})
		if err == nil {
			err = pub.Publish(ctx, e)
		}
		if err != nil {
			logctx.L(ctx, log).Warn("announce the end of a scan", zap.String("project_id", projectID.Hex()), zap.Error(err))
		}
	}
}

// scanFiler makes the tasks of the findings. Its task service starts the tier prediction of
// a new task like the hub's does: predict is nil where this waiter runs none.
func scanFiler(tasks task.Storage, find scantasks.Finder, projects project.Storage, audits audit.Service, predict task.CreateHook, gate tasksvc.EpicGate, tiers scantasks.Tiers, pub event.Publisher, log *zap.Logger) (*scantasks.Filer, error) {
	svc, err := tasksvc.New(tasksvc.Config{EpicGate: gate, Storage: tasks, ProjectStorage: projects, Publisher: pub, AuditService: audits, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("task service of the security scans: %w", err)
	}
	if predict != nil {
		svc.AddCreateHook(predict)
	}
	return &scantasks.Filer{Tasks: scanTaskStore{svc, find}, Tiers: tiers, Log: log}, nil
}

// scanTaskStore makes a finding's task through the task service, which numbers it and sends
// its events, and finds it in storage.
type scanTaskStore struct {
	*tasksvc.TaskService
	scantasks.Finder
}
