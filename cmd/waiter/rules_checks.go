package main

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/rulescheck"
	rulesstore "iamhero.dev/internal/rulescheck/storage"
	"iamhero.dev/pkg/mg"
)

// wireLimitsAndChecks wires the limit warnings and the expiry of code-rules check tries.
func wireLimitsAndChecks(ctx context.Context, w worker.Worker, c client.Client, cfg *config.Config, ses *mg.Session, log *zap.Logger) error {
	if err := wireLimitWarn(ctx, w, c, cfg, ses, log); err != nil {
		return err
	}
	// A silent machine's try ends also when no machine asks for work.
	rulescheck.Register(w, &rulescheck.Service{Jobs: rulesstore.New(ses)})
	return rulescheck.EnsureSchedule(ctx, c, cfg.Temporal.TaskQueue)
}
