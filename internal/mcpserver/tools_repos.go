// Package mcpserver — tools_repos.go: a project's repos (HERO-90). A project
// is not always a monorepo, so it has a list; each repo is a git remote
// routing rule, the same list the project page shows under "Repos & routing".
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// ProjectRepos is the part of the routing service the repo tools use.
type ProjectRepos interface {
	ListRoutes(ctx context.Context, projectID string) (*agentevent.RouteList, error)
	AddRepo(ctx context.Context, projectID, remote, label string) (*eventmodel.Route, int, error)
	RemoveRepo(ctx context.Context, projectID, remote string) error
	// ProposeRepo adds a repo as pending, for API tokens (HERO-271).
	ProposeRepo(ctx context.Context, projectID, remote, label, proposedBy string) (*eventmodel.Route, error)
	// Directory rules (tools_dirs.go): a token's add_directory is pending too.
	AddDirectory(ctx context.Context, projectID, dir string) (*eventmodel.Route, int, error)
	ProposeDirectory(ctx context.Context, projectID, dir, proposedBy string) (*eventmodel.Route, error)
	RemoveDirectory(ctx context.Context, projectID, dir string) error
}

// ProjectKeyIn names a project.
type ProjectKeyIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
}

// AddRepoIn is the add_repo input.
type AddRepoIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	Remote     string `json:"remote" jsonschema:"git remote in any form: github.com/owner/repo, https://..., git@github.com:owner/repo.git"`
	Label      string `json:"label,omitempty" jsonschema:"short name of the repo in this project, e.g. backend (max 40)"`
}

// RemoveRepoIn is the remove_repo input.
type RemoveRepoIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	Remote     string `json:"remote" jsonschema:"git remote of the repo to remove, any URL form"`
}

// RepoView is one repo of a project.
type RepoView struct {
	Remote string `json:"remote"`
	Label  string `json:"label,omitempty"`
	// Status is confirmed (in use) or pending (proposed through an API token,
	// ignored by runs, routing and delivery until the owner confirms it).
	Status     string `json:"status"`
	ProposedBy string `json:"proposed_by,omitempty"`
	ProposedAt string `json:"proposed_at,omitempty"`
}

// ReposOut is the result of the repo tools.
type ReposOut struct {
	ProjectKey string     `json:"project_key"`
	Repos      []RepoView `json:"repos"`
	// Directories are the directory routing rules (folders without a git
	// remote, monorepo sub-folders), with the same status as repos.
	Directories []DirectoryView `json:"directories"`
	// Linked is how many past events an added rule caught (add_repo and
	// add_directory;
	// 0 for a pending repo, it links nothing yet).
	Linked int `json:"linked,omitempty"`
}

func (s *Server) registerRepoTools() {
	if s.cfg.Repos == nil {
		return
	}
	addTool(s.mcp, &mcp.Tool{Name: "list_project_repos", Description: "List a project's repos (a project can have several: backend, frontend, infra) and its directory rules. Example: {\"project_key\":\"HERO\"}.", Annotations: readOnly}, s.listRepos)
	addTool(s.mcp, &mcp.Tool{Name: "add_repo", Description: "Add a repo to a project. From an API token the repo is added as pending (status pending in the result) and the owner confirms it on the project page; until then no run, hook routing, GitHub delivery or auto-merge uses it. Run tokens may not call it. Confirmed repos link hook events of sessions in them to the project (also the last 30 days). Example: {\"project_key\":\"HERO\",\"remote\":\"github.com/alice/portal\",\"label\":\"app\"}."}, s.addRepo)
	s.registerDirectoryTools()
	addTool(s.mcp, &mcp.Tool{Name: "remove_repo", Description: "Remove a repo from a project, pending or confirmed; events already linked stay. Example: {\"project_key\":\"HERO\",\"remote\":\"github.com/alice/portal\"}."}, s.removeRepo)
}

// refuseRunToken keeps run tokens out of the repo tools: a run token reaches
// one task only (the run gate refuses add_repo and remove_repo for it as
// well; this is the second wall). Agent, assistant and personal tokens may
// call them since HERO-271: add_repo from a token is only a proposal.
func refuseRunToken(ctx context.Context, what string) error {
	if tok := tokenhandlers.TokenFromContext(ctx); tok != nil && tok.IsRun() {
		return errx.Forbidden(what + " is not available to a run token")
	}
	return nil
}

// projectIDByKey resolves a key through the project service (tenant and
// token areas apply).
func (s *Server) projectIDByKey(ctx context.Context, key string) (id, canonicalKey string, err error) {
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return "", "", err
	}
	p := idx.byKey(key)
	if p == nil {
		return "", "", errx.NotFound("project not found: " + key)
	}
	return p.ID.Hex(), p.Key, nil
}

func (s *Server) reposOut(ctx context.Context, pid, key string) (ReposOut, error) {
	list, err := s.cfg.Repos.ListRoutes(ctx, pid)
	if err != nil {
		return ReposOut{}, err
	}
	out := ReposOut{ProjectKey: key, Repos: []RepoView{}, Directories: []DirectoryView{}}
	for i := range list.Routes {
		r := &list.Routes[i]
		if r.Kind == eventmodel.RouteGitRemote {
			v := RepoView{Remote: r.Pattern, Label: r.Label, Status: r.StatusLabel(), ProposedBy: r.ProposedBy}
			if r.IsPending() {
				v.ProposedAt = r.ProposedAt.UTC().Format(time.RFC3339)
			}
			out.Repos = append(out.Repos, v)
		} else {
			out.Directories = append(out.Directories, directoryView(r))
		}
	}
	return out, nil
}

func (s *Server) listRepos(ctx context.Context, _ *mcp.CallToolRequest, in ProjectKeyIn) (*mcp.CallToolResult, ReposOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ReposOut{}, err
	}
	pid, key, err := s.projectIDByKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReposOut{}, err
	}
	out, err := s.reposOut(ctx, pid, key)
	return nil, out, err
}

func (s *Server) addRepo(ctx context.Context, _ *mcp.CallToolRequest, in AddRepoIn) (*mcp.CallToolResult, ReposOut, error) {
	if err := refuseRunToken(ctx, "add_repo"); err != nil {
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
		_, err = s.cfg.Repos.ProposeRepo(ctx, pid, in.Remote, in.Label, tok.NameForTeam())
	} else {
		_, n, err = s.cfg.Repos.AddRepo(ctx, pid, in.Remote, in.Label)
	}
	if err != nil {
		return nil, ReposOut{}, err
	}
	out, err := s.reposOut(ctx, pid, key)
	out.Linked = n
	return nil, out, err
}

func (s *Server) removeRepo(ctx context.Context, _ *mcp.CallToolRequest, in RemoveRepoIn) (*mcp.CallToolResult, ReposOut, error) {
	if err := refuseRunToken(ctx, "remove_repo"); err != nil {
		return nil, ReposOut{}, err
	}
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ReposOut{}, err
	}
	pid, key, err := s.projectIDByKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, ReposOut{}, err
	}
	if err = s.cfg.Repos.RemoveRepo(ctx, pid, in.Remote); err != nil {
		return nil, ReposOut{}, err
	}
	out, err := s.reposOut(ctx, pid, key)
	return nil, out, err
}
