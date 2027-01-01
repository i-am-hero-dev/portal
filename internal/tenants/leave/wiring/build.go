// Package wiring builds the cleanup after a member leaves from the stores of the
// domains it touches; the waiter runs it.
package wiring

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	tokensvc "iamhero.dev/internal/apitoken/service"
	tokenstore "iamhero.dev/internal/apitoken/storage"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	ghinstallstorage "iamhero.dev/internal/ghinstall/storage"
	"iamhero.dev/internal/live"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/runner"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/internal/tenants/leave"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// nothingAvailable: runs only end here, none is started.
type nothingAvailable struct{}

func (nothingAvailable) Available(context.Context, *taskmodel.Task) (bool, error) { return false, nil }

// Build makes a Cleaner over the stores of ses. workflows hears of the runs that
// end; pub carries the changes to the open pages.
func Build(ses *mg.Session, workflows runner.Workflows, tasks *taskstore.MongoStorage, projects *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (*leave.Cleaner, error) {
	taskSvc, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: tasks},
		Storage:  tasks, ProjectStorage: projects, Publisher: pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("leaving members: task service: %w", err)
	}
	keys := tokenstore.NewMongoStorage(ses)
	keySvc, err := tokensvc.New(keys, log)
	if err != nil {
		return nil, fmt.Errorf("leaving members: keys: %w", err)
	}
	runStore := runnerstore.NewRunStorage(ses)
	runSvc, err := runnersvc.NewRuns(runnersvc.RunConfig{Runs: runStore, Tasks: taskSvc, Available: nothingAvailable{}, Workflows: workflows, Log: log})
	if err != nil {
		return nil, fmt.Errorf("leaving members: runs: %w", err)
	}
	runSvc.SetTokens(keySvc)
	return &leave.Cleaner{
		Rows: tenantstorage.New(ses), Keys: keys, Machines: runnerstore.NewMongoStorage(ses), Tasks: taskSvc,
		GitHub: ghinstallstorage.New(ses), Defaults: runnerstore.NewDefaultStorage(ses),
		EndRuns: func(ctx context.Context) (int, error) { return runSvc.EndOwner(ctx, runStore) },
		Changed: func(ctx context.Context, tenantID string) {
			evt, eerr := eventmodel.NewEvent(live.SettingsListTopic, tenantID, "leaving", map[string]string{"list": live.ListTokens})
			if eerr == nil {
				eerr = pub.Publish(ctx, evt)
			}
			if eerr != nil {
				logctx.L(ctx, log).Warn("announce revoked keys", zap.Error(eerr))
			}
		},
		Log: log, Now: utc.Now,
	}, nil
}
