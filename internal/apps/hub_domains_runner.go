// Package apps — hub_domains_runner.go wires the agent runner registry and
// runs (HERO-156): pairing, runner tokens, Settings → Runners, the run
// service and its Temporal workflow client.
package apps

import (
	"context"
	"errors"
	"fmt"
	"iamhero.dev/internal/contexts"

	"iamhero.dev/internal/live"

	"iamhero.dev/internal/attachment"

	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/delivery"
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
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/gtd"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertemporal "iamhero.dev/internal/runner/temporal"
	taskmodel "iamhero.dev/internal/task/model"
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
	// projects: the tenant's projects, for model endpoints (HERO-158).
	projects runnersvc.Projects
	// ents applies the plan: runner cap and daily agent runs (HERO-260).
	ents *entitlements.Service
	// deliveries holds the PRs GitHub reported per task (HERO-96).
	deliveries *deliverysvc.Service
	gtd        *gtd.Service
	// temporal is the app's client (nil when Temporal is down); runs use a
	// client on the runs namespace made from it (wireRunsTemporal).
	temporal client.Client
}

// wireRunners creates the runner handler and registers its public routes
// (pairing + runner API) on app. It must run before the session and API
// token middlewares: a runner sends its own bearer token. It also installs
// the repo: and template: tag checks on the task service (HERO-164, HERO-286). The limiter is the
// device sign-in one: the same fixed-window brake, keys prefixed per use.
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
	h.SetRunDefaults(runDefaults)
	wireAutoMerge(d, cfg, runDefaults, log)
	h.RegisterPublicRoutes(app)
	return h, nil
}

// gtdAvailability answers "is this task a next action now" with the same
// engine as the next-actions view, so a deferred task, one waiting on
// another, or one in a paused context is never run.
type gtdAvailability struct{ svc *gtd.Service }

func (g gtdAvailability) Available(ctx context.Context, t *taskmodel.Task) (bool, error) {
	snap, err := g.svc.Snapshot(ctx)
	if err != nil {
		return false, fmt.Errorf("gtd snapshot: %w", err)
	}
	return snap.Index.Available(t), nil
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
	app.Hooks().OnPreShutdown(func() error {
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

// appPRs adapts the App client to the run service (number + URL).
type appPRs struct{ *githubapp.AppClient }

func (a appPRs) OpenPR(ctx context.Context, token, owner, name, head, base, title, body string) (number int, url string, err error) {
	pr, err := a.AppClient.OpenPR(ctx, token, owner, name, head, base, title, body)
	if err != nil {
		return 0, "", err
	}
	return pr.Number, pr.URL, nil
}

// taskPRs reads the PRs of a task from its delivery record.
type taskPRs struct{ svc *deliverysvc.Service }

func (p taskPRs) PRBranches(ctx context.Context, taskID bson.ObjectID) ([]string, error) {
	rec, err := p.svc.Get(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rec.PRs))
	for i := range rec.PRs {
		out = append(out, rec.PRs[i].Repo+" "+rec.PRs[i].Branch)
	}
	return out, nil
}

// runAttacher adapts the attachment service to the run service.
type runAttacher struct{ svc *attachment.Service }

func (a runAttacher) Add(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (string, error) {
	att, err := a.svc.Add(ctx, taskID, name, data)
	if err != nil {
		return "", err
	}
	return att.Name, nil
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
