// Package apps — hub_domains_runner.go wires the agent runner registry and runs:
// pairing, runner tokens, Settings → Runners, the run service and its Temporal client.
package apps

import (
	"context"
	"fmt"

	"iamhero.dev/internal/contexts"

	"iamhero.dev/internal/live"

	"iamhero.dev/internal/attachment"

	deliverysvc "iamhero.dev/internal/delivery/service"

	githubapp "iamhero.dev/internal/github"

	"github.com/gofiber/fiber/v3"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/pkg/temporalzap"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/automerge"
	limitstore "iamhero.dev/internal/claudelimits/storage"
	"iamhero.dev/internal/limitwarn"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/gtd"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/mg"
)

// runnerDeps are what runs need from the rest of the hub.
type runnerDeps struct {
	// tasks is the concrete service: it also takes the repo: tag checker.
	tasks    *tasksvc.TaskService
	contexts *contexts.Service // plain-tag gate before repo:/template: (HERO-319); optional
	routes   agentevent.Routes // project repos, for repo: tags (HERO-164)
	// installs are the GitHub App installations bound to tenants; with the
	// App key configured, runs can push and open PRs as the App (HERO-170).
	installs githubapp.Installations
	// tokens mints task-scoped MCP tokens for agent runs (HERO-165).
	tokens runnersvc.RunTokens
	// live pushes run changes to open task pages (HERO-160).
	live *live.Hub
	// attachments stores result files of scratch auto runs (HERO-189).
	attachments *attachment.Service
	// comments stores the reviews of check@v1 runs.
	comments *tasksvc.CommentServiceImpl
	// projects: the tenant's projects, for model endpoints (HERO-158).
	projects runnersvc.Projects
	// ents applies the plan: runner cap and daily agent runs (HERO-260).
	ents *entitlements.Service
	// deliveries holds the PRs GitHub reported per task (HERO-96).
	deliveries *deliverysvc.Service
	gtd        *gtd.Service
	// temporal is the app's client (nil when down); runs use wireRunsTemporal's.
	temporal client.Client
	// tiers builds the tier line of an auto run's prompt; optional.
	tiers runnersvc.TierNotes
}

// wireRunners creates the runner handler and registers its public routes
// (pairing + runner API) on app. It must run before the session and API
// token middlewares: a runner sends its own bearer token. It also installs the repo: and
// template: tag checks on the task service. The limiter is the device sign-in one.
func wireRunners(startupCtx context.Context, app *fiber.App, cfg *config.Config, mongoSession *mg.Session, rdb *redis.Client, d *runnerDeps, log *zap.Logger) (*runnerhandlers.Handler, error) {
	store := runnerstore.NewMongoStorage(mongoSession)
	if err := store.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure runner indexes: %w", err)
	}
	svc, err := runnersvc.New(runnersvc.Config{
		Storage: store, Pairings: runnerstore.NewPairingStore(rdb),
		Limiter: devicelogin.NewLimiter(rdb), Log: log.Named("runner"),
	})
	if err != nil {
		return nil, fmt.Errorf("init runner service: %w", err)
	}
	limitStore := limitstore.New(mongoSession) // the history of each Claude profile's usage
	if err = limitStore.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure claude limit indexes: %w", err)
	}
	svc.SetLimits(limitStore)
	runStore := runnerstore.NewRunStorage(mongoSession)
	if err = runStore.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure run indexes: %w", err)
	}
	runs, err := runnersvc.NewRuns(runnersvc.RunConfig{
		Runs: runStore, Tasks: d.tasks, Available: gtdAvailability{d.gtd},
		Workflows: runnertemporal.NewClient(wireRunsTemporal(app, cfg, d.temporal, log)), Log: log.Named("runs"),
	})
	if err != nil {
		return nil, fmt.Errorf("init run service: %w", err)
	}
	runs.SetDelivery(wireRunnerApp(cfg, d.installs, log), d.tasks)
	runs.SetTokens(d.tokens)
	runs.SetRepoRoutes(d.routes)
	runs.SetRunnerCheck(store)
	// A lease long-polls for 25 s: end the waiting ones when the hub stops, or the drain waits for them.
	stopLeases := make(chan struct{})
	runs.SetStopping(stopLeases)
	onShutdown(app, log, phaseStopIntake, "release waiting leases", func() error {
		close(stopLeases)
		return nil
	})
	if d.live != nil {
		runs.SetNotifier(d.live)
	}
	if d.attachments != nil {
		runs.SetAttacher(runAttacher{d.attachments})
	}
	epStore := runnerstore.NewEndpointStorage(mongoSession)
	if err = epStore.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure endpoint indexes: %w", err)
	}
	endpoints := runnersvc.NewEndpoints(epStore, d.projects, keyring(cfg, log))
	endpoints.SetProduction(cfg.App.Env == "production")
	runs.SetAgentRuns(endpoints, d.tasks)
	if d.comments != nil {
		runs.SetReviewer(d.comments)
	}
	if d.deliveries != nil {
		runs.SetTaskPRs(taskPRs{d.deliveries})
	}
	wireRunnerEntitlements(d.ents, svc, runs)
	h := runnerhandlers.New(svc, cfg.App.BaseURL, log.Named("runner"))
	h.SetRuns(runs)
	h.SetSecretMarker(runStore) // HERO-267: runs that got secrets
	verifyTpls := runnerstore.NewVerifyTemplateStorage(mongoSession)
	if err = verifyTpls.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure verify template indexes: %w", err)
	}
	h.SetVerifyTemplates(verifyTpls) // HERO-285
	wireRunTemplates(d, runs, verifyTpls)
	h.SetEndpoints(endpoints)
	if err = wireRunnerUpdates(cfg, h, log); err != nil {
		return nil, err
	}
	// The Apple Developer Team ID (the vault's vault_apple_team_id, already in
	// the hub env as APPLE_TEAM_ID) signs the macOS CLI; the download offer
	// reports it so the installer can verify the signature.
	h.SetCLITeamID(cfg.Apple.TeamID)
	h.SetTaskKeys(d.tasks)
	if d.deliveries != nil {
		h.SetTaskPRStates(taskPRs{d.deliveries})
	}
	dfStore := runnerstore.NewDefaultStorage(mongoSession)
	if err = dfStore.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure run default indexes: %w", err)
	}
	logStore := runnerstore.NewRunLogStorage(mongoSession)
	if err = logStore.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure run log indexes: %w", err)
	}
	runLogs := runnersvc.NewRunLogs(logStore, runStore, d.tasks, devicelogin.NewLimiter(rdb), log.Named("runlog"))
	if d.live != nil {
		runLogs.SetNotifier(d.live)
	}
	h.SetRunLogs(runLogs)
	runDefaults := runnersvc.NewRunDefaults(dfStore, d.projects, d.tasks, svc)
	runDefaults.SetRepoRoutes(d.routes)
	runs.SetRepoDefaults(runDefaults)
	runs.SetPipelineDefaults(runDefaults)
	h.SetRunDefaults(runDefaults)
	wireAutoMerge(d, cfg, runDefaults, log)
	// The weekly-limit warning on Settings -> Runners and in Today; the pushes
	// are the waiter's job (it has the push keys), so no Pushes/Owners here.
	h.SetLimitWarnings(&limitwarn.Service{Runners: svc, Samples: limitStore, Log: log.Named("limitwarn")})
	h.RegisterPublicRoutes(app)
	return h, nil
}

// wireRunsTemporal dials Temporal on the runs namespace. It reuses the main
// client when the namespaces are the same (local dev). nil when Temporal is
// unreachable, like the main client.
func wireRunsTemporal(app *fiber.App, cfg *config.Config, main client.Client, log *zap.Logger) client.Client {
	if cfg.Temporal.RunsNS() == cfg.Temporal.Namespace {
		return main
	}
	tc, err := client.Dial(client.Options{
		HostPort: cfg.Temporal.Host, Namespace: cfg.Temporal.RunsNS(), Logger: temporalzap.New(log),
	})
	if err != nil {
		log.Warn("temporal runs namespace unavailable: agent runs disabled", zap.String("namespace", cfg.Temporal.RunsNS()), zap.Error(err))
		return nil
	}
	onShutdown(app, log, phaseClients, "temporal runs client", func() error {
		tc.Close()
		return nil
	})
	return tc
}

// wireRunnerApp makes the App client for branch delivery; nil (delivery by
// the runner's gh only) when the App key is not configured or unusable.
func wireRunnerApp(cfg *config.Config, installs githubapp.Installations, log *zap.Logger) runnersvc.AppGitHub {
	if cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" || installs == nil {
		log.Info("github app key not configured: runs deliver only through the runner's gh")
		return nil
	}
	c, err := githubapp.NewAppClient(cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64, installs)
	if err != nil {
		log.Error("github app client for run delivery", zap.Error(err))
		return nil
	}
	return appPRs{c}
}

// wireAutoMerge lets a completed check run on an agent PR start the
// auto-merge workflow in the waiter (HERO-171). It needs Temporal and the
// GitHub App key (the waiter merges as the App); the per-project opt-in is
// asked on every trigger, so a project that did not opt in starts nothing.
func wireAutoMerge(d *runnerDeps, cfg *config.Config, defaults *runnersvc.RunDefaults, log *zap.Logger) {
	if d.deliveries == nil || d.temporal == nil || cfg.GitHubApp.AppID == "" || cfg.GitHubApp.PrivateKeyB64 == "" {
		log.Info("auto-merge of agent PRs off: needs Temporal and the GitHub App key")
		return
	}
	d.deliveries.SetAutoMerge(automerge.NewStarter(d.temporal, cfg.Temporal.TaskQueue, defaults.AutoMergeEnabled))
}
