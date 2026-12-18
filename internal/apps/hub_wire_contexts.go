// Package apps — hub_wire_contexts.go wires the context registry (HERO-319).
package apps

import (
	"context"
	"time"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/contextreview"
	"iamhero.dev/internal/embedding"
	gtdweb "iamhero.dev/internal/gtd/web"
	"iamhero.dev/internal/live"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/mg"
)

// wireContexts builds the context registry. Without an embedding endpoint
// it still works: contexts are stored unchecked and ranked by words.
func wireContexts(ctx context.Context, ses *mg.Session, cfg *config.Config, log *zap.Logger) (*contexts.Service, error) {
	store := contexts.NewStore(ses.Collection(contexts.Collection))
	if err := store.EnsureIndexes(ctx); err != nil {
		return nil, err
	}
	var emb contexts.Embedder
	if cfg.Embed.Enabled() {
		c, err := embedding.NewClient(cfg.Embed.Model, log.Named("contexts.embed"),
			embedding.Endpoint{Name: "gpu-box", URL: cfg.Embed.PrimaryURL, Token: cfg.Embed.PrimaryToken, Timeout: 2 * time.Second},
			embedding.Endpoint{Name: "cpu", URL: cfg.Embed.FallbackURL, Token: cfg.Embed.FallbackToken, Timeout: 3 * time.Second},
		)
		if err != nil {
			return nil, err
		}
		emb = c
	} else {
		log.Info("contexts: no embedding endpoint, new contexts are not checked for duplicates")
	}
	svc, err := contexts.NewService(store, emb, log.Named("contexts"))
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

// reviewContexts starts the LLM merge review after each created context
// (HERO-319 step 4). Off without Temporal or an LLM key: the waiter then has
// no reviewer registered either.
func reviewContexts(ctxs *contexts.Service, tc client.Client, cfg *config.Config, log *zap.Logger) {
	if ctxs == nil || tc == nil || (cfg.LLM.AnthropicKey == "" && cfg.LLM.OpenAIKey == "") {
		log.Info("context merge review off: no Temporal or no LLM key")
		return
	}
	ctxs.OnCreated(contextreview.Starter(tc, cfg.Temporal.TaskQueue, log.Named("contextreview")))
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
