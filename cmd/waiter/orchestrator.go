// Package main — orchestrator.go starts the orchestrators of projects: what
// happens in a project, or the heartbeat, wakes a workflow that starts one run.
package main

import (
	"context"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	tokenstore "iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assignnotify"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/notice"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	orchstore "iamhero.dev/internal/orchestrator/storage"
	orchtemporal "iamhero.dev/internal/orchestrator/temporal"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/reaction"
	runnermodel "iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	"iamhero.dev/internal/runner/turnlimit"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tierwire "iamhero.dev/internal/tasktier/wire"
	thoughtsvc "iamhero.dev/internal/thought/service"
	thoughtstore "iamhero.dev/internal/thought/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// noSessions: the waiter offers the owner no sessions to choose from.
type noSessions struct{}

func (noSessions) SessionsByID(context.Context, bson.ObjectID, []string) ([]orchestrator.Session, error) {
	return nil, errx.Conflict("the waiter lists no sessions")
}

func (noSessions) OpenSessions(context.Context, bson.ObjectID) ([]orchestrator.Session, error) {
	return nil, errx.Conflict("the waiter lists no sessions")
}

func (noSessions) Session(context.Context, bson.ObjectID, string) (*orchestrator.Session, error) {
	return nil, errx.Conflict("the waiter lists no sessions")
}

// tasksByKey finds the goal; its id in place of the key is not needed here.
type tasksByKey struct{ s *taskstore.MongoStorage }

func (t tasksByKey) GetByKey(ctx context.Context, key string) (*taskmodel.Task, error) {
	return t.s.FindByKey(ctx, key)
}

func newOrchestratorNudges(ses *mg.Session, c client.Client, cfg *config.Config, log *zap.Logger) *orchtemporal.Nudges {
	return &orchtemporal.Nudges{Orchestrators: orchstore.New(ses), Temporal: c, Queue: cfg.Temporal.TaskQueue, Log: log.Named("orchestrator")}
}

// newOrchestrator builds the service. runs is the client of the runs namespace.
// The automatic reviews ask it as well whether their budget allows one more.
func newOrchestrator(ctx context.Context, c, runs client.Client, cfg *config.Config, ses *mg.Session, rdb *redis.Client, projects *projectstore.MongoStorage, claims runnertemporal.ClaimReleaser, pub event.Publisher, nudges *orchtemporal.Nudges, log *zap.Logger) (*orchsvc.Service, error) {
	log = log.Named("orchestrator")
	plans, err := newPlans(ses, projects, pub, log)
	if err != nil {
		return nil, fmt.Errorf("plans for orchestrators: %w", err)
	}
	ents, err := entitlements.New(entitlements.Config{Plans: plans, Counters: entitlements.NewRedisCounters(rdb), Logger: log})
	if err != nil {
		return nil, fmt.Errorf("allowance for orchestrators: %w", err)
	}
	store := orchstore.New(ses)
	if err = store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	notes, err := thoughtsvc.New(thoughtsvc.Config{Storage: thoughtstore.NewMongoStorage(ses, log), Publisher: pub, Logger: log})
	if err != nil {
		return nil, fmt.Errorf("inbox notes of the orchestrators: %w", err)
	}
	releases, err := newCandidates(ses, projects, log)
	if err != nil {
		return nil, err
	}
	hands, err := newHandOuts(ses, projects, pub, log)
	if err != nil {
		return nil, err
	}
	tests, err := waiterTestSource(cfg, ses, rdb, log)
	if err != nil {
		return nil, err
	}
	readers := &orchsvc.Readers{
		Waits: tasksvc.NewReadingService(taskstore.NewMongoStorage(ses, log), pub, log),
		MayRead: (&runnersvc.CommitReviews{
			Runs: runnerstore.NewRunStorage(ses), Machines: runnerstore.NewMongoStorage(ses), Repos: tierwire.ConfirmedRepos(ses), Now: utc.Now,
		}).MayRead,
	}
	svc, err := orchsvc.New(&orchsvc.Config{
		Store: store, Facts: orchstore.NewFacts(ses), Events: orchstore.NewEvents(ses).WithTests(testsNotOver(ses, cfg.TestTrain.On, tests, log)), Tasks: tasksByKey{taskstore.NewMongoStorage(ses, log)}, Sessions: noSessions{},
		Notify: &notice.Budgets{Inbox: notes, Push: assignnotify.NewTemporalStarter(c, cfg.Temporal.TaskQueue), BaseURL: cfg.App.BaseURL, Log: log},
		Own: &runnersvc.OrchestratorRuns{
			Runs: runnerstore.NewRunStorage(ses), Hosts: runnersvc.Hosts{Logins: &runnersvc.ClaudeLogins{Limits: runnerstore.NewRunStorage(ses), Endpoints: runnerstore.NewEndpointStorage(ses), Now: utc.Now}, Runners: runnerstore.NewMongoStorage(ses), Defaults: runnersvc.NewRunDefaults(runnerstore.NewDefaultStorage(ses), nil, nil, nil)},
			Ticks: runnerstore.NewSessionStore(ses), Workflows: runnertemporal.NewClient(runs), Plan: ents, Log: log, Now: utc.Now,
			Limit: newTurnLimit(ses, claims, pub, log),
		},
		Hosted: (&runnersvc.CommitReviews{Machines: runnerstore.NewMongoStorage(ses), Now: utc.Now}).Hosted,
		Changed: func(ctx context.Context, tenantID string, projectID bson.ObjectID) {
			e, eerr := eventmodel.NewEvent(live.OrchestratorChangedTopic, tenantID, "orchestrator", map[string]string{"projectID": projectID.Hex()})
			if eerr == nil {
				eerr = pub.Publish(ctx, e)
			}
			if eerr != nil {
				log.Warn("announce orchestrator change", zap.String("project_id", projectID.Hex()), zap.Error(eerr))
			}
		},
		Readers:  readers,
		Wake:     nudges.Keep,
		HandOuts: hands,
		Releases: releases,
		Calls:    runnerstore.NewSessionStore(ses),
		Logger:   log,
	})
	if err != nil {
		return nil, fmt.Errorf("init the orchestrator: %w", err)
	}
	// The gate asks the orchestrator whether it is on, and its budget pays the readings.
	texts, err := newTextGate(ctx, ses, taskstore.NewMongoStorage(ses, log), svc, pub, log)
	if err != nil {
		return nil, err
	}
	hands.Gate = texts
	hosted := &runnersvc.CommitReviews{
		Budget: svc, Runs: runnerstore.NewRunStorage(ses), Worked: runnerstore.NewRunStorage(ses), Machines: runnerstore.NewMongoStorage(ses),
		Comments: taskstore.NewCommentMongoStorage(ses, log), Repos: tierwire.ConfirmedRepos(ses), Workflows: runnertemporal.NewClient(runs), Plan: ents, Log: log, Now: utc.Now,
		Asked: reaction.NewStore(ses),
	}
	readers.Again = func(ctx context.Context, projectID bson.ObjectID) (time.Time, error) {
		return texts.ReadAgain(ctx, projectID, hosted)
	}
	return svc, nil
}

// newTurnLimit ends a turn that hangs, also when the worker of the runs is away.
func newTurnLimit(ses *mg.Session, claims runnertemporal.ClaimReleaser, pub event.Publisher, log *zap.Logger) *turnlimit.Limit {
	return &turnlimit.Limit{
		Runs: runnerstore.NewRunStorage(ses), Tokens: tokenstore.NewMongoStorage(ses), Claims: claims, Now: utc.Now,
		Announce: func(ctx context.Context, r *runnermodel.Run) {
			e, err := eventmodel.NewEvent(live.RunChangedTopic, r.TenantID, "orchestrator", map[string]string{"taskID": r.TaskID.Hex()})
			if err == nil {
				err = pub.Publish(ctx, e)
			}
			if err != nil {
				log.Warn("announce run change", zap.String("run", r.ID.Hex()), zap.Error(err))
			}
		},
	}
}

// wireOrchestrator registers the workflow and gives every active project one.
// It returns what the run worker tells when a run is over.
func wireOrchestrator(ctx context.Context, w worker.Worker, c client.Client, svc *orchsvc.Service, nudges *orchtemporal.Nudges, waits orchtemporal.Waits, cfg *config.Config, log *zap.Logger) (func(context.Context, string, bson.ObjectID) error, error) {
	log = log.Named("orchestrator")
	orchtemporal.Register(w, &orchtemporal.Activity{Waker: svc})
	orchtemporal.RegisterLogs(w, svc)
	orchtemporal.RegisterSweep(w, nudges)
	orchtemporal.RegisterWaits(w, waits)
	if err := orchtemporal.EnsureLogsSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return nil, err
	}
	if err := orchtemporal.EnsureSweepSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return nil, err
	}
	if err := orchtemporal.EnsureWaitsSchedule(ctx, c, cfg.Temporal.TaskQueue); err != nil {
		return nil, err
	}
	if err := nudges.All(ctx); err != nil {
		log.Warn("some orchestrators wait for the next sweep", zap.Error(err))
	}
	return func(ctx context.Context, tenantID string, runID bson.ObjectID) error {
		ctx = tenant.Set(ctx, tenantID)
		projectID, ours, eerr := svc.RunEnded(ctx, runID)
		if eerr != nil || !ours {
			return eerr
		}
		nudges.Project(ctx, projectID)
		return nil
	}, nil
}
