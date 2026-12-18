// Package mcpserver — tools_dirs.go: a project's directory rules. A folder
// without a git remote (notes, run outputs, a scratch prototype) can only be
// routed to a project by its path. Agents know which folders they work in,
// so they may propose them; like add_repo from a token, the rule stays
// pending until the owner confirms it on the project page, because a too
// short prefix would pull every session of a computer into one project.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	eventmodel "iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
)

// DirectoryIn is the add_directory / remove_directory input.
type DirectoryIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	Path       string `json:"path" jsonschema:"absolute folder on the agent's computer, at least two levels deep, e.g. /Users/me/code/app; matches it and everything below"`
}

// DirectoryView is one directory rule of a project.
type DirectoryView struct {
	Path string `json:"path"`
	// Status is confirmed (routes events) or pending (proposed through an
	// API token, routes nothing until the owner confirms it).
	Status     string `json:"status"`
	ProposedBy string `json:"proposed_by,omitempty"`
	ProposedAt string `json:"proposed_at,omitempty"`
}

func directoryView(r *eventmodel.Route) DirectoryView {
	v := DirectoryView{Path: r.Pattern, Status: r.StatusLabel(), ProposedBy: r.ProposedBy}
	if r.IsPending() {
		v.ProposedAt = r.ProposedAt.UTC().Format(time.RFC3339)
	}
	return v
}

func (s *Server) registerDirectoryTools() {
	addTool(s.mcp, &mcp.Tool{Name: "add_directory", Description: "Route Claude Code hook events of sessions in a folder (and below it) to a project; for folders without a git remote. From an API token the rule is added as pending and the owner confirms it on the project page; until then it routes nothing. Confirming also links the last 30 days. Run tokens may not call it. Example: {\"project_key\":\"HERO\",\"path\":\"/Users/me/code/notes\"}."}, s.addDirectory)
	addTool(s.mcp, &mcp.Tool{Name: "remove_directory", Description: "Remove a directory rule from a project, pending or confirmed; events already linked stay. Example: {\"project_key\":\"HERO\",\"path\":\"/Users/me/code/notes\"}."}, s.removeDirectory)
}

func (s *Server) addDirectory(ctx context.Context, _ *mcp.CallToolRequest, in DirectoryIn) (*mcp.CallToolResult, ReposOut, error) {
	if err := refuseRunToken(ctx, "add_directory"); err != nil {
		return nil, ReposOut{}, err
	}
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ReposOut{}, err
	}
	pid, key, err := s.projectIDByKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReposOut{}, err
	}
	var n int
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil {
		// Any API token only proposes: the owner confirms on the project page.
		_, err = s.cfg.Repos.ProposeDirectory(ctx, pid, in.Path, tok.Name)
	} else {
		_, n, err = s.cfg.Repos.AddDirectory(ctx, pid, in.Path)
	}
	if err != nil {
		return nil, ReposOut{}, err
	}
	out, err := s.reposOut(ctx, pid, key)
	out.Linked = n
	return nil, out, err
}

func (s *Server) removeDirectory(ctx context.Context, _ *mcp.CallToolRequest, in DirectoryIn) (*mcp.CallToolResult, ReposOut, error) {
	if err := refuseRunToken(ctx, "remove_directory"); err != nil {
		return nil, ReposOut{}, err
	}
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ReposOut{}, err
	}
	pid, key, err := s.projectIDByKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReposOut{}, err
	}
	if err = s.cfg.Repos.RemoveDirectory(ctx, pid, in.Path); err != nil {
		return nil, ReposOut{}, err
	}
	out, err := s.reposOut(ctx, pid, key)
	return nil, out, err
}
