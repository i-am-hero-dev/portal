package apps

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventsvc "iamhero.dev/internal/agentevent/service"
	agentmsgstore "iamhero.dev/internal/agentmsg/storage"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/assignnotify"
	"iamhero.dev/internal/event"
	pubmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	"iamhero.dev/internal/orchestrator/handout"
	orchmodel "iamhero.dev/internal/orchestrator/model"
	orchnotice "iamhero.dev/internal/orchestrator/notice"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	orchstore "iamhero.dev/internal/orchestrator/storage"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/task/followup"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/thought"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// newOrchestrator returns what builds the orchestrator service once the other
// services exist: it needs the session list, which the routes own. Built once,
// for the pages and for MCP. The hub starts the runs that work for an
// orchestrator and hands out its own; the waiter starts that one.
func newOrchestrator(ctx context.Context, ses *mg.Session, tc client.Client, nudges hubNudges, notes thought.Service, cfg *config.Config, log *zap.Logger) func(d *routeDeps) (*orchsvc.Service, error) {
	var svc *orchsvc.Service
	return func(d *routeDeps) (*orchsvc.Service, error) {
		if svc != nil {
			return svc, nil
		}
		if d.agentSessions.list == nil {
			log.Error("the orchestrator is off: no session list")
			return nil, nil //nolint:nilnil // the hub goes on without it
		}
		store := orchstore.New(ses)
		if err := store.EnsureIndexes(ctx); err != nil {
			return nil, err
		}
		asks := orchstore.NewAsks(ses)
		if err := asks.EnsureIndexes(ctx); err != nil {
			return nil, err
		}
		c := &orchsvc.Config{
			Asks:  asks,
			Calls: runnerstore.NewSessionStore(ses), Mail: agentmsgstore.New(ses),
			Store: store, Facts: orchstore.NewFacts(ses), Events: orchestratorEvents(ses, d.tests), Tasks: d.taskSvc, Sessions: projectSessions{list: d.agentSessions.list, settings: store},
			Hosted:  (&runnersvc.CommitReviews{Machines: runnerstore.NewMongoStorage(ses), Now: utc.Now}).Hosted,
			Changed: announceProject(d.publisher, live.OrchestratorChangedTopic, log), Logger: log.Named("orchestrator"),
			Admit: followup.NewNamedLock(d.redis, log.Named("orchestrator"), "orchestrator:mail:",
				"another message to this orchestrator is being stored: send it again. Nothing was sent"),
		}
		told := &orchnotice.Budgets{Inbox: notes, BaseURL: cfg.App.BaseURL, Log: log.Named("orchestrator")}
		if tc != nil {
			told.Push = assignnotify.NewTemporalStarter(tc, cfg.Temporal.TaskQueue)
		}
		c.Notify = told
		if nudges.n != nil {
			c.Wake = nudges.n.Keep
		}
		var runs *runnersvc.Runs
		if d.runners != nil {
			runs, _ = d.runners.Runs().(*runnersvc.Runs)
		}
		if runs != nil {
			c.Stopper = runs
			c.Executors = &runnersvc.ExecutorRuns{Runs: runs, Hosts: runnersvc.Hosts{Logins: &runnersvc.ClaudeLogins{Limits: runnerstore.NewRunStorage(ses), Endpoints: runnerstore.NewEndpointStorage(ses), Now: utc.Now}, Runners: runnerstore.NewMongoStorage(ses), Defaults: d.runners.RunDefaults()}}
		}
		starts := &handout.Hands{Hold: messageHold(ses), Tasks: d.taskSvc}
		c.MayStart = starts.StartStep
		built, err := orchsvc.New(c)
		if err != nil {
			return nil, fmt.Errorf("init the orchestrator: %w", err)
		}
		if reader, rErr := taskReader(d, built); rErr != nil {
			log.Error("a critical task whose text is not read counts as startable", zap.Error(rErr))
		} else {
			starts.Gate = reader
		}
		if runs != nil {
			runs.SetOrchestratorGate(built)
		}
		if events, ok := d.agentEvents.(*eventsvc.Service); ok {
			events.OnOpened(built.PickUp)
		}
		svc = built
		return svc, nil
	}
}

// announceProject wakes the open pages of the project with this topic; a lost
// event only delays a page.
func announceProject(pub event.Publisher, topic string, log *zap.Logger) func(ctx context.Context, tenantID string, projectID bson.ObjectID) {
	return func(ctx context.Context, tenantID string, projectID bson.ObjectID) {
		e, err := pubmodel.NewEvent(topic, tenantID, "hub", map[string]string{"projectID": projectID.Hex()})
		if err == nil {
			err = pub.Publish(ctx, e)
		}
		if err != nil {
			logctx.L(ctx, log).Warn("announce project change", zap.String("topic", topic), zap.String("project_id", projectID.Hex()), zap.Error(err))
		}
	}
}

type sessionLister interface {
	ListSessionsWith(ctx context.Context, ids []string) ([]eventmodel.SessionRow, error)
	SessionsWithProjects(ctx context.Context, ids []string) ([]eventmodel.SessionRow, error)
}

type chosenReader interface {
	Get(ctx context.Context, projectID bson.ObjectID) (*orchmodel.Settings, error)
}

// orchestratorEvents reads with the tests of the tasks; tests is nil where nobody reads them.
func orchestratorEvents(ses *mg.Session, tests *testtrain.Board) *orchstore.Events {
	events := orchstore.NewEvents(ses)
	if tests == nil {
		return events
	}
	return events.WithTests(tests.NotOver)
}
