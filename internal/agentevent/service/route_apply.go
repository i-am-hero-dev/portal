package service

import (
	"context"

	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/taskkey"

	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
)

// routeEvent assigns an event of an unbound session to a project through the
// routing rules (global hook mode), and to a task when the branch name holds
// a task key of that project. It only sets fields on ev: it never binds the
// session, so liveness and claim renewal stay exclusive to claim_task.
// A failure to read the rules is logged and leaves the event unrouted; the
// back-fill of a later rule can still pick it up.
func (s *Service) routeEvent(ctx context.Context, h *model.Hook, ev *model.Event) {
	if s.cfg.Routes == nil {
		return
	}
	routes, err := s.cfg.Routes.ListRoutes(ctx)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("load agent routes", zap.Error(err))
		return
	}
	r := model.MatchRoute(routes, h.Place())
	if r == nil || !ev.AllowsArea(r.Area) {
		return // no rule, or the token may not see the rule's project
	}
	ev.ProjectID, ev.ProjectKey = &r.ProjectID, r.ProjectKey
	if key := taskkey.First(h.GitBranch, r.ProjectKey); key != "" {
		if b, _ := s.resolve(ctx, key); b != nil {
			ev.TaskID, ev.TaskKey = &b.TaskID, b.TaskKey
		}
	}
}
