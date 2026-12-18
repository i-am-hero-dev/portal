// Package mcpserver — tools_links_list.go is the list_tasks_by_link tool:
// "which other tasks come from this meeting / repo / PR". It is a NEW
// read-only tool on purpose: adding fields to get_task or list_tasks would
// change output schemas that connected clients have cached.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// ListTasksByLinkIn is the list_tasks_by_link input.
type ListTasksByLinkIn struct {
	URL string `json:"url" jsonschema:"a link URL (https, http or obsidian), as stored on a task's links"`
}

func (s *Server) registerLinkTools() {
	if s.cfg.LinkQueries == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{
		Name: "list_tasks_by_link",
		Description: "List the tasks (open and done, newest first, max 200) that have the same link, for example every task from one meeting transcript or one repo. " +
			"URLs are compared normalised: scheme and host case, trailing slash, #fragment and utm_* parameters are ignored, and an obsidian:// link is identified by its vault and file. " +
			"Only tasks you may see are listed. Example: {\"url\":\"obsidian://open?vault=notes&file=meetings%2F2026-11-26\"}.",
		Annotations: readOnly,
	}, s.listTasksByLink)
}

func (s *Server) listTasksByLink(ctx context.Context, _ *mcp.CallToolRequest, in ListTasksByLinkIn) (*mcp.CallToolResult, ListTasksOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, ListTasksOut{}, err
	}
	key := taskmodel.LinkKey(in.URL)
	if key == "" {
		return nil, ListTasksOut{}, errx.Validation("url must be a valid https://, http://, obsidian:// or vault: link")
	}
	tasks, err := s.cfg.LinkQueries.ListByLink(ctx, key)
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	out := ListTasksOut{Tasks: make([]TaskView, 0, len(tasks))}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, s.view(ctx, t, idx, false))
	}
	return nil, out, nil
}
