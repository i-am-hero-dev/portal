// Package apps — hub_mcp.go mounts the MCP endpoint for AI agents.
package apps

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertags "iamhero.dev/internal/runner/tags"
	"iamhero.dev/internal/task"
	tasksvc "iamhero.dev/internal/task/service"
)

// registerMCP mounts POST /mcp on the protected group: agents reach it with
// an API token (see apitoken middleware), browsers with their session.
// A wiring error only disables MCP; the rest of the hub keeps working.
func registerMCP(protected fiber.Router, d *routeDeps, log *zap.Logger) {
	cfg := mcpserver.Config{Tasks: d.taskSvc, LinkQueries: d.linkQueries, LinkEditor: linkEditor(d.taskSvc), Messages: d.agentInbox, Repos: d.agentRoutes, Deliveries: d.deliverySvc, Comments: d.commentSvc, Projects: d.projSvc, Inbox: d.inboxSvc, GTD: d.gtdSvc, Feedback: d.feedbackSvc, Attachments: d.attachSvc, Highlights: d.highlightSvc, Liveness: d.liveness, Transcripts: d.transcripts, BaseURL: d.baseURL, Logger: log.Named("mcp")}
	if d.runners != nil && d.runners.Runs() != nil {
		cfg.Runs = mcpRuns{svc: d.runners.Runs(), machines: d.runners.Machines()}
	}
	if d.runners != nil {
		if vt, ok := d.runners.VerifyTemplateStore().(mcpserver.VerifyTemplateStore); ok {
			cfg.VerifyTemplates = vt
		}
		if sr, ok := d.runners.SecretMarkerStore().(mcpserver.SecretRunChecker); ok {
			cfg.SecretRuns = sr
		}
	}
	if merger, mErr := tasksvc.NewMergeService(d.taskSvc, d.commentSvc, log.Named("merge")); mErr == nil {
		cfg.Merger = merger
	}
	srv, err := mcpserver.New(&cfg)
	if err != nil {
		log.Error("mcp endpoint disabled", zap.Error(err))
		return
	}
	if d.embeddings != nil { // a typed nil would make the interface non-nil
		srv.WithEmbeddings(d.embeddings)
	}
	if d.vaults != nil {
		srv.WithVaults(d.vaults)
	}
	srv.WithContexts(d.contexts) // nil keeps list_contexts/create_context off
	srv.RegisterRoutes(protected)
	log.Info("mcp endpoint mounted", zap.String("path", "/mcp"))
}

// linkEditor returns the task service as a task.LinkEditor; nil (tools not
// offered) if the configured service does not implement it.
func linkEditor(svc task.Service) task.LinkEditor {
	if le, ok := svc.(task.LinkEditor); ok {
		return le
	}
	return nil
}

// The MCP template tools find the store by a type assertion above; this
// keeps a signature drift a compile error instead of tools that silently
// vanish.
var _ mcpserver.VerifyTemplateStore = (*runnerstore.VerifyTemplateStorage)(nil)

// wireRunTemplates gives the run service the templates and the scheduled
// runs, and the task service the template: tag check (HERO-286), the
// context gate and the context push (HERO-319, HERO-320).
func wireRunTemplates(d *runnerDeps, runs *runnersvc.Runs, tpls *runnerstore.VerifyTemplateStorage) {
	runs.SetTemplates(tpls)
	runs.SetScheduled(d.tasks)
	d.tasks.SetTagChecker(runnertags.RepoChecker{Routes: d.routes, Templates: tpls})
	gateContexts(d.tasks, d.contexts)
	notifyContexts(d.contexts, d.live)
}

// Found by assertion above (HERO-290): keep it a compile error.
var _ mcpserver.SecretRunChecker = (*runnerstore.RunStorage)(nil)
