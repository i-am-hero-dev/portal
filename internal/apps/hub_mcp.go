// Package apps — hub_mcp.go mounts the MCP endpoint for AI agents.
package apps

import (
	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/toollists"
	orchsvc "iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	runnersvc "iamhero.dev/internal/runner/service"
	runnerstore "iamhero.dev/internal/runner/storage"
	runnertags "iamhero.dev/internal/runner/tags"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/followup"
	"iamhero.dev/internal/task/readfirst"
	tasksvc "iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/version"
)

var _ mcpserver.SessionReleaser = (*eventsvc.Service)(nil)

// registerMCP mounts POST /mcp on the protected group: agents reach it with
// an API token (see apitoken middleware), browsers with their session.
// A wiring error only disables MCP; the rest of the hub keeps working.
func registerMCP(protected fiber.Router, d *routeDeps, log *zap.Logger) {
	cfg := mcpserver.Config{Tasks: d.taskSvc, LinkQueries: d.linkQueries,
		SearchQueries: d.searchQueries, LinkEditor: linkEditor(d.taskSvc), Messages: d.agentInbox, Repos: d.agentRoutes, Deliveries: d.deliverySvc, Comments: d.commentSvc, Projects: d.projSvc, PRD: d.prdSvc, Inbox: d.inboxSvc, GTD: d.gtdSvc, Feedback: d.feedbackSvc, Attachments: d.attachSvc, Highlights: d.highlightSvc, Scheduled: d.reminderSvc, Liveness: d.liveness, Transcripts: d.transcripts, Spend: d.spend, Estimates: d.estimates, Reactions: d.reactions, BaseURL: d.baseURL, Logger: log.Named("mcp")}
	cfg.Coverage = d.coverageStore.FindCoverage
	cfg.ReviewTurns = reactionwire.NewTurns(d.redis, log)
	cfg.FollowUps = followup.New(d.taskSvc, d.linkQueries, followup.NewRedisLock(d.redis, log.Named("followup")), d.baseURL).WithRecords(d.coverageStore)
	cfg.People, cfg.Handoffs, cfg.Holds = d.people, d.handoffs, d.holds
	if d.tests != nil {
		cfg.Tests = d.tests
	}
	if rl, ok := d.commentSvc.(task.ReviewLog); ok {
		cfg.ReviewLog = rl
	}
	cfg.Pages, cfg.PagesBaseURL = d.pageSvc, d.pagesBaseURL // page_upload_url, offered only with a pages domain
	cfg.PublicPagesBaseURL = d.publicPages                  // list_public_pages addresses
	var orch *orchsvc.Service
	if d.runners != nil && d.runners.Runs() != nil {
		var err error
		orch, err = d.orchestrator(d)
		if err != nil {
			log.Error("orchestrator runs disabled", zap.Error(err))
		}
		cfg.Runs = mcpRuns{svc: d.runners.Runs(), machines: d.runners.Machines(), commands: d.runners.SessionCommands(), orchestrator: orch}
	}
	if d.runners != nil {
		if vt, ok := d.runners.VerifyTemplateStore().(mcpserver.VerifyTemplateStore); ok {
			cfg.VerifyTemplates = vt
		}
		if sr, ok := d.runners.SecretMarkerStore().(mcpserver.SecretRunChecker); ok {
			cfg.SecretRuns = sr
		}
	}
	if d.agentSessions.list != nil {
		cfg.Sessions, cfg.SessionMessages = d.agentSessions.list, d.agentInbox
	}
	if d.agentSessions.board != nil { // the hosted orchestrators in list_sessions
		cfg.HostedRuns = d.agentSessions.board.Runs
	}
	if d.agentSessions.store != nil { // a typed nil would make the interface non-nil
		cfg.SessionBinder = d.agentSessions.store
	}
	if ends, ok := d.agentEvents.(mcpserver.SessionReleaser); ok {
		cfg.SessionReleaser = ends
	}
	if d.agentSessions.dispatcher != nil { // a typed nil would make the interface non-nil
		cfg.Dispatcher = d.agentSessions.dispatcher
	}
	cfg.Rooms = roomService(d, log.Named("rooms"))
	cfg.WAL = d.walSvc
	if d.repoFiles != nil { // a typed nil would make the interface non-nil
		cfg.RepoFiles = d.repoFiles
	}
	if merger, mErr := tasksvc.NewMergeService(d.taskSvc, d.commentSvc, log.Named("merge")); mErr == nil {
		cfg.Merger = merger
	}
	if mover, mErr := tasksvc.NewMoveService(d.taskSvc, d.commentSvc, log.Named("move")); mErr == nil {
		cfg.Mover = mover
	}
	srv, err := mcpserver.New(&cfg)
	if err != nil {
		log.Error("mcp endpoint disabled", zap.Error(err))
		return
	}
	if d.embeddings != nil { // a typed nil would make the interface non-nil
		srv.WithEmbeddings(d.embeddings)
	}
	if d.semantic != nil {
		srv.WithSemantic(d.semantic)
	}
	if d.vaults != nil {
		srv.WithVaults(d.vaults)
	}
	if d.redis != nil {
		srv.WithToolNews(toollists.NewRedis(d.redis), version.GitCommit)
	}
	if d.sendLimiter != nil { // a typed nil would make the interface non-nil
		srv.WithSendLimiter(d.sendLimiter)
	}
	if d.runners != nil && d.runners.RunDefaults() != nil { // a typed nil would make the interface non-nil
		srv.WithProjectSettings(d.runners.RunDefaults())
	}
	if d.runners != nil {
		if rs, ok := d.runners.Runs().(*runnersvc.Runs); ok && rs.CommitReviews() != nil { // a typed nil would make the interface non-nil
			srv.WithHostedReviews(rs.CommitReviews())
			if d.reportOpinion != nil {
				wirePicked(d.reportOpinion, rs.CommitReviews())
			}
		}
	}
	if d.merges != nil { // a nil interface would be set as one that merges
		srv.WithMerges(d.merges)
	}
	if d.pulls != nil {
		srv.WithPullRequests(d.pulls)
	}
	if d.paces != nil { // a typed nil would make the interface non-nil
		srv.WithPaces(d.paces)
	}
	if d.reportOpinion != nil { // a typed nil would make the interface non-nil
		srv.WithReportOpinion(d.reportOpinion)
	}
	srv.WithTierSets(d.tierSvc)
	if d.tierPredictor != nil { // a typed nil would make the interface non-nil
		srv.WithPredictionReasons(d.tierPredictor)
	}
	srv.WithReleases(d.releases)
	if d.releases != nil {
		srv.WithCloseRule(d.releases)
	}
	if d.releases != nil && d.deliverySvc != nil {
		srv.WithRebuild(d.releases, d.deliverySvc)
	}
	if orch != nil { // a typed nil would make the interface non-nil
		srv.WithOrchestrators(orch)
		if reader, rErr := taskReader(d, orch); rErr != nil {
			log.Error("tasks are handed out without a review of their text", zap.Error(rErr))
		} else {
			srv.WithTaskReader(reader)
		}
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
// runs, and the task service the template: tag check, the
// context gate and the context push.
func wireRunTemplates(d *runnerDeps, runs *runnersvc.Runs, tpls *runnerstore.VerifyTemplateStorage) {
	runs.SetTemplates(tpls)
	if d.tiers != nil {
		runs.SetTierNotes(d.tiers)
	}
	runs.SetReadFirst(readfirst.Builder{Tasks: d.tasks, Comments: d.comments})
	runs.SetScheduled(d.tasks)
	d.tasks.SetTagChecker(runnertags.RepoChecker{Routes: d.routes, Templates: tpls})
	gateContexts(d.tasks, d.contexts)
	notifyContexts(d.contexts, d.live)
}

// Found by assertion above: keep it a compile error.
var _ mcpserver.SecretRunChecker = (*runnerstore.RunStorage)(nil)

// wirePicked lets the review of a report know the runs that iamhero started for it.
func wirePicked(o *reaction.SecondOpinion, r *runnersvc.CommitReviews) {
	o.Picked, o.PickedCodex = r.Picked, r.PickedCodex
}
