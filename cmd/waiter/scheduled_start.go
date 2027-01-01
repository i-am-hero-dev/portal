// Package main — scheduled_start.go lets a scheduled message start a session
// when none is live.
package main

import (
	"fmt"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// newScheduledStart wires the start: the same run storage, daily allowance
// and run workflow as a start from the task page. runs is the client of the
// runs namespace.
func newScheduledStart(ses *mg.Session, rdb *redis.Client, runs client.Client, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (*runnersvc.ScheduledStart, error) {
	plans, err := newPlans(ses, projects, pub, log)
	if err != nil {
		return nil, fmt.Errorf("plans for scheduled starts: %w", err)
	}
	ents, err := entitlements.New(entitlements.Config{Plans: plans, Counters: entitlements.NewRedisCounters(rdb), Logger: log})
	if err != nil {
		return nil, fmt.Errorf("allowance for scheduled starts: %w", err)
	}
	goals := runnersvc.SessionGoals{Tasks: taskstore.NewMongoStorage(ses, log), Rules: runnerstore.NewDefaultStorage(ses)}
	return &runnersvc.ScheduledStart{
		Runs: runnerstore.NewRunStorage(ses), Runners: runnerstore.NewMongoStorage(ses),
		Workflows: runnertemporal.NewClient(runs), Plan: ents, Goals: goals, Repos: autoMergeSettings{routes: eventstore.NewMongoStorage(ses)}.Repos, Log: log.Named("scheduled-start"), Now: utc.Now,
	}, nil
}
