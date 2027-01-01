package mcpserver

import (
	"context"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
)

// roleToolsOnly leaves in tools/list what a run with a role may call. The agent
// pays for the description of every tool in each of its requests, and all the
// others would be refused anyway (roleGate). The settings of the orchestrator
// are left out for every key that may not manage it.
func roleToolsOnly(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		list, ok := res.(*mcp.ListToolsResult)
		tok := tokenhandlers.TokenFromContext(ctx)
		if err != nil || !ok || list == nil {
			return res, err
		}
		if !tokenhandlers.HasScope(ctx, model.ScopeOrchestratorManage) { // almost every key
			list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool {
				return t.Name == toolOrchestratorSettings || t.Name == toolUpdateOrchestrator || t.Name == toolRebuild
			})
		}
		if tok == nil || !tok.IsRun() || tok.RunRole == "" {
			return list, nil
		}
		list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { // the slice is this request's own
			if tok.IsReviewer() {
				return !toolsOf(tok)[t.Name]
			}
			_, may := orchestratorTools[t.Name]
			return !tok.IsOrchestrator() || !may
		})
		return list, nil
	}
}
