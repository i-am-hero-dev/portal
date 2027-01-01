// Package apps — hub_domains_agentevent.go wires Claude Code hook ingestion.
package apps

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/agentevent/transcriptjob"
	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/live"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// agentEventsWiring is what the hub gets from wireAgentEvents.
type agentEventsWiring struct {
	events      *eventsvc.Service
	transcripts *eventsvc.TranscriptService
	routes      *eventsvc.RouteService
	store       *eventstore.MongoStorage // session bindings, read by the agent inbox hook channel
}

// newTranscriptJobs is nil without Temporal: uploads are then cleaned in the request.
func newTranscriptJobs(tc client.Client, cfg *config.Config) agentevent.TranscriptJobs {
	if tc == nil {
		return nil
	}
	return transcriptjob.NewStarter(tc, cfg.Temporal.TaskQueue)
}

// eventTasks is what the hook events ask of the task service.
type eventTasks interface {
	agentevent.TaskResolver
	agentevent.ClaimRenewer
	agentevent.ClaimReleaser
}

// wireAgentEvents creates the hook event storage and the event and
// transcript services. tasks is the task service, so claimed keys are
// resolved with tenant and area scope.
func wireAgentEvents(ctx context.Context, ses *mg.Session, tasks eventTasks, projects briefProjects, notifier agentevent.ActivityNotifier, pub event.Publisher, jobs agentevent.TranscriptJobs, log *zap.Logger,
) (*agentEventsWiring, error) {
	store := eventstore.NewMongoStorage(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	svc, err := eventsvc.New(eventsvc.Config{
		Storage: store, Tasks: tasks, Renewer: tasks, Releaser: tasks, Intervals: store, Notifier: notifier, Routes: store,
		Claims: tasksvc.NewSearchQueryService(taskstore.NewMongoStorage(ses, log)), Logger: log.Named("agentevent"),
	})
	if err != nil {
		return nil, fmt.Errorf("init agent event service: %w", err)
	}
	tcfg := eventsvc.TranscriptConfig{
		Transcripts: store, Intervals: store, Tasks: tasks, Logger: log.Named("agenttranscript"),
	}
	if jobs != nil { // without Temporal the upload is cleaned in the request
		tcfg.Uploads, tcfg.Jobs = store, jobs
	}
	tr, err := eventsvc.NewTranscriptService(tcfg)
	if err != nil {
		return nil, fmt.Errorf("init agent transcript service: %w", err)
	}
	routes, err := eventsvc.NewRouteService(eventsvc.RouteConfig{
		Storage: store, Sessions: store, Projects: projects, Tasks: tasks, Logger: log.Named("agentroutes"),
	})
	if err != nil {
		return nil, fmt.Errorf("init agent route service: %w", err)
	}
	announce := announceProject(pub, live.RoutesChangedTopic, log)
	routes.OnRulesChange(func(ctx context.Context, projectID bson.ObjectID) {
		announce(ctx, tenant.MustGet(ctx), projectID)
	})
	return &agentEventsWiring{events: svc, transcripts: tr, routes: routes, store: store}, nil
}
