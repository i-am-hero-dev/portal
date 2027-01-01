// Package apps — hub_domains_runner.go wires the agent runner registry and runs:
// pairing, runner tokens, Settings → Runners, the run service and its Temporal client.
package apps

import (
	"context"
	"fmt"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/live"

	deliverysvc "iamhero.dev/internal/delivery/service"

	githubapp "iamhero.dev/internal/github"

	"github.com/gofiber/fiber/v3"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/pkg/temporaltrace"
	"iamhero.dev/pkg/temporalzap"

	"github.com/redis/go-redis/v9"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	limitstore "iamhero.dev/internal/claudelimits/storage"
	"iamhero.dev/internal/devicelogin"
	"iamhero.dev/internal/entitlements"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/limitwarn"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnermodel "iamhero.dev/internal/runner/model"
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
	taskKeys runnerhandlers.TaskKeys
	contexts *contexts.Service      // optional plain-tag gate before repo and template tags
	routes   *eventsvc.RouteService // project repos, for repo: tags
	// installs are the GitHub App installations bound to tenants; with the
	// App key configured, runs can push and open PRs as the App.
	installs githubapp.Installations
	// accounts are the GitHub accounts the person connected to a shared tenant.
	accounts func(ctx context.Context) ([]string, error)
	// tokens mints task-scoped MCP tokens for agent runs.
	tokens runnersvc.RunTokens
	// live pushes run changes to open task pages.
	live        *live.Hub
	members     runnersvc.Members           // who belongs to a shared tenant
	attachments *attachment.Service         // result files of scratch auto runs
	comments    *tasksvc.CommentServiceImpl // stores the reviews of check@v1 runs
	// projects: the tenant's projects, for model endpoints.
	projects runnersvc.Projects
	// ents applies the plan: runner cap and daily agent runs.
	ents *entitlements.Service
	// deliveries holds the PRs GitHub reported per task.
	deliveries *deliverysvc.Service
	gtd        *gtd.Service // the GTD views of the tasks
	// temporal is the app's client (nil when down); runs use wireRunsTemporal's. streams
	// is the Redis client of the event listeners, apart from that of requests.
	temporal client.Client
	streams  *redis.Client
	// tiers builds the tier line of an auto run's prompt; optional.
	tiers runnersvc.TierNotes
	audit audit.Service
	// nudges is told when an offline runner is back.
	nudges hubNudges
	events *redis.Client // where the events are read, nil when none are published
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
	svc.SetMembers(d.members)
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
	appDelivery := wireRunnerApp(cfg, rdb, d.installs, log)
	runs.SetDelivery(appDelivery, d.tasks)
	if gh, ok := appDelivery.(githubapp.RunnerDelivery); ok {
		d.deliveries.SetPRHeads(githubapp.PRHeadsAPI{App: gh.AppClient})
	}
	runs.SetTokens(d.tokens)
	runs.SetRepoRoutes(d.routes)
	runs.SetRunnerCheck(store)
	d.tasks.SetHostedStop(runs.StopHostedTask)
	// A lease long-polls for 25 s: end the waiting ones when the hub stops, or the drain waits for them.
	stopLeases := make(chan struct{})
	runs.SetStopping(stopLeases)
	d.nudges.onRunnerBack(svc)
	onShutdown(app, log, phaseStopIntake, "release waiting leases", func() error {
		close(stopLeases)
		return nil
	})
	if d.live != nil {
		runs.SetNotifier(d.live)
		svc.OnListChange(func(tid string) { d.live.SettingsList(tid, live.ListRunners) })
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
		setReviewer(mongoSession, rdb, cfg, d, runs, log)
		runs.SetReports(d.comments)
	}
	if d.deliveries != nil {
		runs.SetTaskPRs(taskPRs{d.deliveries})
	}
	if err = wireReactions(startupCtx, app, mongoSession, rdb, cfg, d, runs, log); err != nil {
		return nil, err
	}
	wireRunnerEntitlements(d.ents, svc, runs)
	wireCommitReviews(app, mongoSession, d, runs, appDelivery, log)
	h := runnerhandlers.New(svc, cfg.App.BaseURL, log.Named("runner"))
	h.SetRuns(runs)
	h.WithDirectFiles(runStore, d.attachments)
	if d.temporal != nil && appDelivery != nil && rdb != nil {
		if _, keyErr := cfg.Encrypt.Keyring(); keyErr == nil {
			h.SetGitOperations(runnertemporal.GitOperations{Client: d.temporal, Queue: cfg.Temporal.TaskQueue}, runs)
		}
	}
	h.SetSecretMarker(runStore) // runs that got secrets
	verifyTpls := runnerstore.NewVerifyTemplateStorage(mongoSession)
	if err = verifyTpls.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("ensure verify template indexes: %w", err)
	}
	h.SetVerifyTemplates(verifyTpls)
	wireRunTemplates(d, runs, verifyTpls)
	h.SetEndpoints(endpoints)
	if err = wireRunnerUpdates(cfg, mongoSession, h, log); err != nil {
		return nil, err
	}
	// The Apple Developer Team ID (the vault's vault_apple_team_id, already in
	// the hub env as APPLE_TEAM_ID) signs the macOS CLI; the download offer
	// reports it so the installer can verify the signature.
	h.SetCLITeamID(cfg.Apple.TeamID)
	h.SetTaskKeys(d.taskKeys)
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
	eventStore := runnerstore.NewSessionStore(mongoSession)
	if err = eventStore.EnsureIndexes(startupCtx); err != nil {
		return nil, fmt.Errorf("session event indexes: %w", err)
	}
	if err = eventStore.Recover(startupCtx, log); err != nil {
		log.Warn("session event recovery incomplete", zap.Error(err))
	}
	ingest := runnersvc.SessionEvents{Runs: runStore, Store: eventStore}
	if d.live != nil {
		ingest.Notify = d.live
	}
	ingest.Priced = d.nudges.priced
	h.SetSessionEvents(ingest)
	commands := &runnersvc.SessionCommands{Runs: runStore, Store: eventStore, Tasks: d.tasks, Runners: store, Audit: d.audit, Notify: ingest.Notify, Idle: d.nudges.priced}
	if d.live != nil {
		commands.Place = func(r *runnermodel.Run) { d.live.RunChanged(r.TenantID, r.TaskID.Hex()) }
	}
	h.SetSessionCommands(commands)
	runDefaults := runnersvc.NewRunDefaults(dfStore, d.projects, d.tasks, svc)
	approvals := &runnersvc.SessionApprovals{Runs: runStore, Store: eventStore, Tasks: d.tasks, Rules: runDefaults, Repos: confirmedRepos(d.routes), Audit: d.audit, Notify: ingest.Notify}
	h.SetSessionApprovals(approvals)
	h.SetSessionReader(runnersvc.SessionReader{Runners: store, Runs: runStore, Tasks: d.tasks, Store: eventStore, Approvals: approvals})
	runDefaults.SetRepoRoutes(d.routes)
	hookRepoChange(d.routes, runDefaults, d.temporal, mongoSession, cfg, log)
	runDefaults.SetAudit(d.audit)
	runs.SetDefaults(runDefaults)
	wireSessionGoals(mongoSession, d, runs, runDefaults, log)
	h.SetRunDefaults(runDefaults)
	h.SetGitHubAccounts(d.accounts)
	untiePulls(d.deliveries, log)
	// The weekly-limit warning on Settings -> Runners and in Today; the waiter pushes.
	h.SetLimitWarnings(&limitwarn.Service{Runners: svc, Samples: limitStore, Log: log.Named("limitwarn")})
	if err = wireTestJobs(startupCtx, mongoSession, h, runs, cfg.TestTrain.On, stopLeases, trainWaker(mongoSession, d.temporal, cfg), log); err != nil {
		return nil, err
	}
	h.RegisterPublicRoutes(app)
	return h, wireAutoMerge(app, mongoSession, d, cfg, runDefaults, log)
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
		ContextPropagators: temporaltrace.ClientPropagators(),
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
