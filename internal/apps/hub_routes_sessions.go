package apps

import (
	"context"

	"github.com/gofiber/fiber/v3"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventhandlers "iamhero.dev/internal/agentevent/handlers"
	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	agentmsghandlers "iamhero.dev/internal/agentmsg/handlers"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/dispatch"
	roomstore "iamhero.dev/internal/room/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
)

// sessionDeps is what the owner needs to reach running Claude Code sessions:
// the session store (hook channel binding), the tenant-wide list, and the
// Haiku dispatcher. list or dispatcher may be nil (then their UI and MCP
// tools are not offered).
type sessionDeps struct {
	store      *eventstore.MongoStorage
	list       *eventsvc.SessionList
	dispatcher *dispatch.Service
	// runs lets a run token poll its own agent's messages (the runner
	// writes them to the agent's stdin).
	runs runSessions
	// rooms is the room log (#PROJECT, #TASK); nil when its indexes failed.
	rooms *roomstore.Mongo
}

// runSessions finds a run's agent session in the run storage.
type runSessions struct{ store *runnerstore.RunStorage }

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
func newSessionDeps(store *eventstore.MongoStorage, mongo *mg.Session, inbox *agentmsgsvc.Service, anthropicKey string, log *zap.Logger) *sessionDeps {
	d := &sessionDeps{store: store, runs: runSessions{store: runnerstore.NewRunStorage(mongo)}, rooms: newRoomStore(mongo, log)}
	list, err := eventsvc.NewSessionList(store, nil)
	if err != nil {
		log.Error("sessions list disabled", zap.Error(err))
		return d
	}
	d.list = list
	if anthropicKey == "" {
		log.Info("session dispatcher disabled: no ANTHROPIC_API_KEY")
		return d
	}
	svc, err := dispatch.New(dispatch.Config{
		Messages: dispatch.NewAPIClient(anthropicKey), Sessions: list, Sender: inbox, Logger: log.Named("dispatch"),
	})
	if err != nil {
		log.Error("session dispatcher disabled", zap.Error(err))
		return d
	}
	d.dispatcher = svc
	return d
}

// registerSessionRoutes registers the ways the owner reaches a running
// session: the hook channel (GET /api/v1/agent-messages, the session pulls
// its messages) and the /sessions page (list, send, dispatch).
func registerSessionRoutes(protected fiber.Router, d *sessionDeps, inbox *agentmsgsvc.Service, log *zap.Logger) {
	agentmsghandlers.New(d.store, inbox).WithRuns(d.runs).WithRunner(inbox).RegisterRoutes(protected)
	if d.list == nil {
		log.Error("sessions page disabled")
		return
	}
	h := eventhandlers.NewAllSessions(d.list, inbox)
	if d.dispatcher != nil {
		h = h.WithDispatcher(d.dispatcher)
	}
	h.RegisterRoutes(protected)
}
