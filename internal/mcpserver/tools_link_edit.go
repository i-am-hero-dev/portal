// Package mcpserver — tools_link_edit.go implements add_link / remove_link:
// one link at a time, without resending the whole list (HERO-71).
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
)

// AddLinkIn is the add_link input.
type AddLinkIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
	LinkIO
}

// RemoveLinkIn is the remove_link input.
type RemoveLinkIn struct {
	TaskKey string `json:"task_key" jsonschema:"task key such as HERO-12"`
	URL     string `json:"url" jsonschema:"url of the link to remove, exactly as get_task returns it"`
}

// registerLinkEditTools adds the tools when a link editor is configured.
func (s *Server) registerLinkEditTools() {
	if s.cfg.LinkEditor == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{Name: "add_link", Description: "Add one link to a task, keeping the others (same url = update its title/kind/note). Example: {\"task_key\":\"HERO-12\",\"kind\":\"pr\",\"title\":\"Fix redirect\",\"url\":\"https://github.com/acme/app/pull/42\"}. Max 20 links per task. " +
		"A file of a connected GitHub repo, such as a diagram: {\"task_key\":\"HERO-12\",\"kind\":\"file\",\"url\":\"https://github.com/acme/app/blob/<commit sha>/docs/flow.svg\"}; the picture or markdown then shows on the task page, so do not upload it again. A branch in that url is refused. " + vaultLinkHint}, s.addLink)
	addTool(s.mcp, &mcp.Tool{Name: "remove_link", Description: "Remove one link from a task by url. Example: {\"task_key\":\"HERO-12\",\"url\":\"https://github.com/acme/app/pull/42\"}."}, s.removeLink)
}

func (s *Server) addLink(ctx context.Context, _ *mcp.CallToolRequest, in AddLinkIn) (*mcp.CallToolResult, TaskOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if err := s.checkVaultRefs(ctx, in.URL); err != nil {
		return nil, TaskOut{}, err
	}
	l := in.toModel()
	if _, err := s.cfg.LinkEditor.AddLink(ctx, t.ID.Hex(), l); err != nil {
		return nil, TaskOut{}, err
	}
	return s.taskOut(ctx, t.Key)
}

func (s *Server) removeLink(ctx context.Context, _ *mcp.CallToolRequest, in RemoveLinkIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.GetByKey(ctx, in.TaskKey)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if _, err := s.cfg.LinkEditor.RemoveLink(ctx, t.ID.Hex(), in.URL); err != nil {
		return nil, TaskOut{}, err
	}
	return s.taskOut(ctx, t.Key)
}
