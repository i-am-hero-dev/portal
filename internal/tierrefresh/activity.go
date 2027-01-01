package tierrefresh

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
)

// Uses lists which projects take their tiers from which repo.
type Uses interface {
	List(ctx context.Context) ([]tasktier.RepoUse, error)
	// ListTenant is List for the tenant of ctx only.
	ListTenant(ctx context.Context) ([]tasktier.RepoUse, error)
}

// Tiers reads the file again for the given projects and stores the answers. An
// error means that some of the reads may work later.
type Tiers interface {
	RefreshRepo(ctx context.Context, uses []tasktier.RepoUse) error
}

// Activity is the work of both workflows. Its steps can be repeated.
type Activity struct {
	Uses  Uses
	Tiers Tiers
	// Start is Starter.Start.
	Start func(ctx context.Context, repo string) error
	// Wake continues what waited for the read of these projects; nil = nothing
	// waits. It runs after a failed read too, and its error repeats the step.
	Wake func(ctx context.Context, uses []tasktier.RepoUse) error
	Log  *zap.Logger
}

// Refresh reads the tier file of repo for every project that uses it.
func (a *Activity) Refresh(ctx context.Context, repo string) error {
	all, err := a.Uses.List(ctx)
	if err != nil {
		return fmt.Errorf("projects of %s: %w", repo, err)
	}
	var uses []tasktier.RepoUse
	for _, u := range all {
		if u.Repo == repo {
			uses = append(uses, u)
		}
	}
	err = a.Tiers.RefreshRepo(ctx, uses)
	if a.Wake != nil {
		err = errors.Join(err, a.Wake(ctx, uses))
	}
	if err == nil {
		logctx.L(ctx, a.Log).Info("tier file refreshed", zap.String("repo", repo), zap.Int("projects", len(uses)))
		return nil
	}
	logctx.L(ctx, a.Log).Warn("tier file not refreshed", zap.String("repo", repo), zap.Int("projects", len(uses)), zap.Error(err))
	// GitHub said how long to wait: asking earlier only prolongs the limit.
	var limited interface{ RetryAfter() time.Duration }
	if errors.As(err, &limited) {
		return temporal.NewApplicationErrorWithOptions(err.Error(), "RateLimited",
			temporal.ApplicationErrorOptions{NextRetryDelay: limited.RetryAfter()})
	}
	return err
}

// StartAll starts the refresh of each repo in use, once per repo.
func (a *Activity) StartAll(ctx context.Context) error {
	uses, err := a.Uses.List(ctx)
	if err != nil {
		return fmt.Errorf("repos in use: %w", err)
	}
	return a.startEach(ctx, "daily tier refresh", uses)
}

// StartTenant does the same for the projects of ctx's tenant: it bound a GitHub
// App installation, so files it had no access to may be readable now.
func (a *Activity) StartTenant(ctx context.Context) error {
	uses, err := a.Uses.ListTenant(ctx)
	if err != nil {
		return fmt.Errorf("repos in use: %w", err)
	}
	return a.startEach(ctx, "tier refresh after the GitHub App was bound", uses)
}

// startEach starts each repo once and logs what it did. One that does not start
// does not hold up the others.
func (a *Activity) startEach(ctx context.Context, what string, uses []tasktier.RepoUse) error {
	repos := make([]string, 0, len(uses))
	for _, u := range uses {
		repos = append(repos, u.Repo)
	}
	slices.Sort(repos)
	repos = slices.Compact(repos)
	var failed []error
	for _, repo := range repos {
		if err := a.Start(ctx, repo); err != nil {
			logctx.L(ctx, a.Log).Warn("tier refresh not started", zap.String("repo", repo), zap.Error(err))
			failed = append(failed, err)
		}
	}
	logctx.L(ctx, a.Log).Info(what, zap.Int("repos", len(repos)), zap.Int("failed", len(failed)))
	return errors.Join(failed...)
}
