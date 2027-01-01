package main

import (
	"fmt"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	auditstorage "iamhero.dev/internal/audit/storage"
	"iamhero.dev/internal/automerge"
	deliverysvc "iamhero.dev/internal/delivery/service"
	deliverystore "iamhero.dev/internal/delivery/storage"
	"iamhero.dev/internal/entitlements"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/mergeclose"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task/prodcheck"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	tiersvc "iamhero.dev/internal/tasktier/service"
	"iamhero.dev/pkg/mg"
)

// closeDeps are the parts auto-merge has built already.
type closeDeps struct {
	taskStorage *taskstore.MongoStorage
	projects    *projectstore.MongoStorage
	pub         event.Publisher
	comments    *tasksvc.CommentServiceImpl
	records     *deliverystore.Mongo
	said        *deliverystore.Said
	tiers       *tiersvc.Service
	reviews     *reaction.Gate
	rdb         *redis.Client
}

// closesAfterChecks has a task looked at again when its production checks passed: they
// run after the deploy, when the looks that follow a merge are over. Nil without the
// GitHub App key, for then nothing here looks at tasks.
func closesAfterChecks(tc client.Client, cfg *config.Config) prodcheck.Passed {
	if !mergesPRs(cfg) {
		return nil
	}
	return (&mergeclose.Starter{TC: tc, Queue: cfg.Temporal.TaskQueue}).Look
}

// mergesPRs: this waiter has the GitHub App key.
func mergesPRs(cfg *config.Config) bool {
	return cfg.GitHubApp.AppID != "" && cfg.GitHubApp.PrivateKeyB64 != ""
}

// wireMergeClose registers the closing of tasks after their last merge. Its task
// service has every gate that the hub's has: the one of auto-merge closes nothing.
func wireMergeClose(w worker.Worker, tc client.Client, cfg *config.Config, ses *mg.Session, d *closeDeps, log *zap.Logger) error {
	tasks, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: d.taskStorage},
		Storage:  d.taskStorage, ProjectStorage: d.projects, Publisher: d.pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return fmt.Errorf("task service that closes after a merge: %w", err)
	}
	tasks.SetOpenPulls(deliverysvc.Commits{Storage: d.records})
	tasks.SetCloseGate(d.tiers)
	tasks.SetCloseHold(d.reviews)
	tasks.SetNotes(d.comments) // a parent that stays open says why
	plans, err := newPlans(ses, d.projects, d.pub, log)
	if err != nil {
		return fmt.Errorf("plans for production checks: %w", err)
	}
	ents, err := entitlements.New(entitlements.Config{Plans: plans, Counters: entitlements.NewRedisCounters(d.rdb), Logger: log})
	if err != nil {
		return fmt.Errorf("allowance for production checks: %w", err)
	}
	tasks.SetProdChecks(prodcheck.Counted{Inner: prodcheck.NewStarter(tc, cfg.Temporal.TaskQueue), Plan: ents})
	rule, err := newCandidates(ses, d.projects, log)
	if err != nil {
		return err
	}
	mergeclose.Register(w, &mergeclose.Activity{
		Records: d.records, Tasks: automerge.ServiceTasks{Tasks: tasks, Comments: d.comments}, Rule: rule, Live: tasks.ProdChecksLive, Said: d.said, Questions: tasks,
	})
	return wireMergeSweep(w, tc, cfg, ses, d, log)
}
