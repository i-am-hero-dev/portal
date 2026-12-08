// Package apps — hub_domains_tokens.go wires personal API tokens.
package apps

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	tokensvc "iamhero.dev/internal/apitoken/service"
	tokenstore "iamhero.dev/internal/apitoken/storage"
	runnersvc "iamhero.dev/internal/runner/service"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/mg"
)

// wireAPITokens creates the api token storage and service.
func wireAPITokens(startupCtx context.Context, mongoSession *mg.Session, log *zap.Logger) (*tokensvc.Service, error) {
	store := tokenstore.NewMongoStorage(mongoSession)
	if err := store.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure api token indexes: %w", err)
	}
	svc, err := tokensvc.New(store, log.Named("apitoken"))
	if err != nil {
		return nil, fmt.Errorf("init api token service: %w", err)
	}
	return svc, nil
}

// The run service finds these by type assertion (HERO-288); a signature
// drift must be a compile error, not claims that silently stay.
var (
	_ runnersvc.RunTokenIDs = (*tokensvc.Service)(nil)
	_ runnersvc.RunClaims   = (*tasksvc.TaskService)(nil)
)
