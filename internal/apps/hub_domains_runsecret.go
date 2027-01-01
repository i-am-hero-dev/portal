// Package apps — hub_domains_runsecret.go wires run secrets (HERO-166):
// Project → Run secrets, and the sealed blobs on a runner's lease.
package apps

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runsecrethandlers "iamhero.dev/internal/runsecret/handlers"
	runsecretservice "iamhero.dev/internal/runsecret/service"
	runsecretstorage "iamhero.dev/internal/runsecret/storage"
	"iamhero.dev/pkg/mg"
)

// wireRunSecrets makes the service, gives the runner handler its lease
// source and returns the page handler (registered on the session group).
func wireRunSecrets(ctx context.Context, mongoSession *mg.Session, runners *runnerhandlers.Handler, projects runsecretservice.Projects, tasks runsecretservice.Tasks, log *zap.Logger) (*runsecrethandlers.Handler, error) {
	store := runsecretstorage.New(mongoSession)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, fmt.Errorf("ensure run secret indexes: %w", err)
	}
	svc := runsecretservice.New(store, runners, projects, tasks, log.Named("runsecret"))
	runners.SetSecrets(svc)
	return runsecrethandlers.New(svc), nil
}
