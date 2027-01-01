// Package main — run_claims.go: a run failed by its Temporal deadline frees
// the claims its agent's tokens held, like a run ended through the hub
// (HERO-288 review).
package main

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	tokenstore "iamhero.dev/internal/apitoken/storage"
	auditstorage "iamhero.dev/internal/audit/storage"
	epicqasvc "iamhero.dev/internal/epicqa/service"
	epicqastore "iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	"iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// runClaimReleaser frees an ended run's claims through the task service,
// so each release is logged on the task as by the runner.
type runClaimReleaser struct {
	ids   runnersvc.RunTokenIDs
	tasks runnersvc.RunClaims
}

var _ runnertemporal.ClaimReleaser = runClaimReleaser{}

func (c runClaimReleaser) ReleaseRunClaims(ctx context.Context, r *model.Run) error {
	return runnersvc.ReleaseRunClaims(tenant.Set(ctx, r.TenantID), c.ids, c.tasks, r)
}

func newRunClaimReleaser(ses *mg.Session, taskStorage *taskstore.MongoStorage, projStorage *projectstore.MongoStorage, pub event.Publisher, log *zap.Logger) (runnertemporal.ClaimReleaser, error) {
	tSvc, err := tasksvc.New(tasksvc.Config{
		EpicGate: &epicqasvc.Gate{Records: epicqastore.New(ses), Tasks: taskStorage},
		Storage:  taskStorage, ProjectStorage: projStorage, Publisher: pub,
		AuditService: auditstorage.NewMongoStorage(ses, log), Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("run claims task service: %w", err)
	}
	return runClaimReleaser{ids: tokenstore.NewMongoStorage(ses), tasks: tSvc}, nil
}
