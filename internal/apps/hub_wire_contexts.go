// Package apps — hub_wire_contexts.go wires the context registry (HERO-319).
package apps

import (
	"context"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/contexts"
	gtdweb "iamhero.dev/internal/gtd/web"
	"iamhero.dev/internal/live"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/mg"
)

// wireContexts builds the context registry. It never embeds: a new or
// redescribed context is checked by words at once and by meaning in the
// background (reviewContexts).
func wireContexts(ctx context.Context, ses *mg.Session, log *zap.Logger) (*contexts.Service, error) {
	store := contexts.NewStore(ses.Collection(contexts.Collection))
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	svc, err := contexts.NewService(store, log.Named("contexts"))
	if err != nil {
		return nil, err
	}
	return svc.WithTasks(ses.Collection(contexts.TasksCollection)), nil
}

// gateContexts puts the context gate in front of whatever tag checker the
// task service has (repo:/template:, set by the runner wiring), so plain
// tags set by agents must name a registered context.
func gateContexts(tasks *tasksvc.TaskService, ctxs *contexts.Service) {
	if ctxs == nil {
		return
	}
	tasks.SetTagChecker(contexts.Gate{Contexts: ctxs, Next: tasks.TagChecker()})
}

// reviewContexts starts the background check after each created or
// redescribed context: by meaning (embedding, when configured) and then the
// LLM merge review (when an LLM key is set). Off without Temporal.
func reviewContexts(ctxs *contexts.Service, tc client.Client, cfg *config.Config, log *zap.Logger) {
	if ctxs == nil || tc == nil {
		log.Info("context review off: no Temporal")
		return
	}
	model := ""
	if cfg.Embed.Enabled() {
		model = cfg.Embed.Model
	}
	ctxs.OnCreated(contextreview.Starter(tc, cfg.Temporal.TaskQueue, model, log.Named("contextreview")))
}

// withContextsPage lets /contexts show and edit the registry. A nil
// registry is not passed on: a typed nil would make the interface non-nil.
func withContextsPage(opts []gtdweb.HandlerOption, ctxs *contexts.Service) []gtdweb.HandlerOption {
	if ctxs == nil {
		return opts
	}
	return append(opts, gtdweb.WithContexts(ctxs))
}

// notifyContexts pushes gtd-changed to a tenant's open pages when its
// contexts change, so /contexts and the sidebar follow an agent's
// create_context or merge_contexts without a reload (HERO-320 review).
func notifyContexts(ctxs *contexts.Service, hub *live.Hub) {
	if ctxs == nil || hub == nil {
		return
	}
	ctxs.SetNotifier(func(tid string) { hub.Publish(tid, live.Message{Event: live.EventGTDChanged}) })
}
