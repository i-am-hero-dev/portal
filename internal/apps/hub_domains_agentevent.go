// Package apps — hub_domains_agentevent.go wires Claude Code hook ingestion.
package apps

import (
	"context"
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/mg"
)

// agentEventsWiring is what the hub gets from wireAgentEvents.
type agentEventsWiring struct {
	events      *eventsvc.Service
	transcripts *eventsvc.TranscriptService
	routes      *eventsvc.RouteService
	store       *eventstore.MongoStorage // session bindings, read by the agent inbox hook channel
}

// wireAgentEvents creates the hook event storage and the event and
// transcript services. tasks is the task service, so claimed keys are
// resolved with tenant and area scope.
func wireAgentEvents(ctx context.Context, ses *mg.Session, tasks interface {
	agentevent.TaskResolver
	agentevent.ClaimRenewer
}, projects agentevent.ProjectResolver, notifier agentevent.ActivityNotifier, log *zap.Logger,
) (*agentEventsWiring, error) {
	store := eventstore.NewMongoStorage(ses)
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	svc, err := eventsvc.New(eventsvc.Config{Storage: store, Tasks: tasks, Renewer: tasks, Intervals: store, Notifier: notifier, Routes: store, Logger: log.Named("agentevent")})
	if err != nil {
		return nil, fmt.Errorf("init agent event service: %w", err)
	}
	tr, err := eventsvc.NewTranscriptService(eventsvc.TranscriptConfig{
		Transcripts: store, Intervals: store, Tasks: tasks, Logger: log.Named("agenttranscript"),
	})
	if err != nil {
		return nil, fmt.Errorf("init agent transcript service: %w", err)
	}
	routes, err := eventsvc.NewRouteService(eventsvc.RouteConfig{
		Storage: store, Sessions: store, Projects: projects, Tasks: tasks, Logger: log.Named("agentroutes"),
	})
	if err != nil {
		return nil, fmt.Errorf("init agent route service: %w", err)
	}
	return &agentEventsWiring{events: svc, transcripts: tr, routes: routes, store: store}, nil
}
