package apps

import (
	"context"
	"time"

	tokenstore "iamhero.dev/internal/apitoken/storage"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventhandlers "iamhero.dev/internal/agentevent/handlers"
	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	agentmsghandlers "iamhero.dev/internal/agentmsg/handlers"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/dispatch"
	orchstore "iamhero.dev/internal/orchestrator/storage"
	roomstore "iamhero.dev/internal/room/storage"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// sessionDeps is what the owner needs to reach running Claude Code sessions:
// the session store (hook channel binding), the tenant-wide list, and the
// Haiku dispatcher. list or dispatcher may be nil (then their UI and MCP
// tools are not offered).
type sessionDeps struct {
	store *eventstore.MongoStorage
	// pages is the store as the Sessions pages and the hook channel use it.
	pages      sessionStore
	list       *eventsvc.SessionList
	dispatcher *dispatch.Jobs
	// runs lets a run token poll its own agent's messages (the runner
	// writes them to the agent's stdin).
	runs runSessions
	// rooms is the room log (#PROJECT, #TASK); nil when its indexes failed.
	rooms *roomstore.Mongo
	// machines tells when each machine's runner last called in.
	machines tenantRunnersSeen
	// weeks reads the weekly counts of runner-hosted sessions.
	weeks *runnersvc.WeekCounts
	// board puts the Sessions page together; set with list.
	board *eventsvc.SessionBoard
	// projects are read without their long texts.
	projects briefProjects
}

// runSessions finds a run's agent session in the run storage.
type runSessions struct{ store agentevent.HostedRuns }

// RunSessionID returns the session the runner reported for the run.
func (r runSessions) RunSessionID(ctx context.Context, tenantID, runID string) (string, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return "", errx.Forbidden("bad run id")
	}
	run, err := r.store.Get(ctx, tenantID, id)
	if err != nil {
		return "", err
	}
	return run.SessionID, nil
}

// newSessionDeps builds the list and, when an Anthropic key is configured,
// the dispatcher. Failures only switch the feature off, logged.
func newSessionDeps(store *eventstore.MongoStorage, projects briefReader, mongo *mg.Session, anthropicKey string, tc client.Client, queue string, log *zap.Logger) *sessionDeps {
	d := assembleSessions(&sessionSources{
		events: store, projects: projects, holds: taskstore.NewMongoStorage(mongo, log),
		runners: runnerstore.NewMongoStorage(mongo), roles: orchstore.New(mongo),
		runs: runnerstore.NewRunStorage(mongo), calls: runnerstore.NewSessionStore(mongo),
		weeks: runnerstore.NewWeekCountStorage(mongo), keys: tokenstore.NewMongoStorage(mongo).KeyRights,
	}, log)
	d.store, d.rooms = store, newRoomStore(mongo, log)
	if d.list == nil {
		return d
	}
	if anthropicKey == "" || tc == nil {
		log.Info("session dispatcher disabled: model or Temporal unavailable")
		return d
	}
	jobs := dispatch.NewJobs(mongo, tc, queue)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := jobs.EnsureIndexes(ctx); err != nil {
		log.Error("session dispatcher indexes", zap.Error(err))
		return d
	}
	d.dispatcher = jobs
	return d
}

// registerSessionRoutes registers the ways the owner reaches a running
// session: the hook channel (GET /api/v1/agent-messages, the session pulls
// its messages) and the /sessions page (list, send, dispatch).
func registerSessionRoutes(protected fiber.Router, d *sessionDeps, inbox *agentmsgsvc.Service, tasks eventsvc.TaskHolds, folders eventhandlers.FolderRules, log *zap.Logger) {
	agentmsghandlers.New(d.pages, inbox).WithRuns(d.runs).WithRunner(inbox).RegisterRoutes(protected)
	if d.list == nil {
		log.Error("sessions page disabled")
		return
	}
	h := eventhandlers.NewAllSessions(d.list, d.board, inbox).
		WithStuckActions(&eventsvc.StuckActions{Store: d.pages, Msgs: inbox, Tasks: tasks, Machines: d.machines}).
		WithRunnerWeeks(d.weeks).
		WithFolders(d.projects, folders)
	if d.dispatcher != nil {
		h = h.WithDispatcher(d.dispatcher)
	}
	h.RegisterRoutes(protected)
}

// projectPanel is the sessions panel of the project page.
func (d *sessionDeps) projectPanel(svc agentevent.ProjectSessions) *eventhandlers.SessionHandler {
	if d.list == nil { // a typed nil would make the interface non-nil
		return eventhandlers.NewSessions(svc, d.projects, nil, nil)
	}
	return eventhandlers.NewSessions(svc, d.projects, d.list, d.board)
}
