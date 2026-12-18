// Package main — assignnotify.go registers the push to a task's assignee: the
// hub starts a workflow when a task is assigned, commented or moved, and this
// worker sends it to the assignee's devices.
package main

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assignnotify"
	pushwiring "iamhero.dev/internal/push/wiring"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
)

// wireAssignNotify registers the workflow. It is registered even when web push
// is off (no VAPID keys): the hub starts the workflow regardless, and an
// unregistered workflow type would fail again and again. With push off the
// activity finishes at once and sends nothing.
func wireAssignNotify(ctx context.Context, w worker.Worker, cfg *config.Config, ses *mg.Session, log *zap.Logger) error {
	pushSvc, err := pushwiring.Build(ctx, ses, cfg.Push, log)
	if err != nil {
		return fmt.Errorf("assignee notice push: %w", err)
	}
	tenantSvc, err := tenantservice.New(tenantstorage.New(ses))
	if err != nil {
		return fmt.Errorf("assignee notice tenants: %w", err)
	}
	assignnotify.Register(w, &assignnotify.Activity{Push: pushSvc, Members: tenantSvc, Log: log.Named("assignnotify")})
	log.Info("assignee notice registered", zap.Bool("push", pushSvc.Enabled()))
	return nil
}
