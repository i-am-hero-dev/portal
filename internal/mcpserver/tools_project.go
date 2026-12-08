// Package mcpserver — tools_project.go lets agents create and change
// projects (the key is derived from the name, as in the UI).
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// CreateProjectIn is the create_project input.
type CreateProjectIn struct {
	Name        string `json:"name" jsonschema:"project name; the key (e.g. HERO) is derived from it"`
	Description string `json:"description,omitempty" jsonschema:"what the project is about, markdown"`
	Type        string `json:"type,omitempty" jsonschema:"parallel (default), sequential or single_action"`
	Area        string `json:"area,omitempty" jsonschema:"area of responsibility, e.g. work or home"`
}

// UpdateProjectIn is the update_project input; omitted fields stay unchanged.
type UpdateProjectIn struct {
	ProjectKey      string  `json:"project_key" jsonschema:"project key such as HERO"`
	Name            *string `json:"name,omitempty"`
	Description     *string `json:"description,omitempty" jsonschema:"what the project is about and its goals (stable), markdown"`
	Overview        *string `json:"overview,omitempty" jsonschema:"current state: what is being done, problems, markdown; empty string clears"`
	Type            *string `json:"type,omitempty" jsonschema:"parallel, sequential or single_action"`
	Status          *string `json:"status,omitempty" jsonschema:"active, on_hold (someday/maybe), dropped or done"`
	Area            *string `json:"area,omitempty" jsonschema:"empty string clears"`
	ReviewEveryDays *int    `json:"review_every_days,omitempty" jsonschema:"weekly review interval, 1..365"`
}

// ProjectOut is the create/update_project result.
type ProjectOut struct {
	Project ProjectDetail `json:"project"`
}

// ProjectDetail is a project with its GTD fields.
type ProjectDetail struct {
	ProjectView
	Type   string `json:"type"`
	Status string `json:"status"`
	Area   string `json:"area,omitempty"`
	// Overview is the project's current state; OverviewUpdatedAt is RFC3339.
	Overview          string `json:"overview,omitempty"`
	OverviewUpdatedAt string `json:"overview_updated_at,omitempty"`
}

// GetProjectIn is the get_project input.
type GetProjectIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
}

func (s *Server) registerProjectTools() {
	addTool(s.mcp, &mcp.Tool{Name: "create_project", Description: "Create a project; its key (used in task keys like HERO-12) is derived from the name. Example: {\"name\":\"Pump station\",\"type\":\"sequential\",\"area\":\"Home\"}."}, s.createProject)
	addTool(s.mcp, &mcp.Tool{Name: "get_project", Description: "Get one project with its description (goals) and overview (current state, with overview_updated_at). Example: {\"project_key\":\"HERO\"}.", Annotations: readOnly}, s.getProject)
	addTool(s.mcp, &mcp.Tool{Name: "update_project", Description: "Change a project's name, description (goals), overview (current state), type, status, area or review interval. Example: {\"project_key\":\"PUMP\",\"status\":\"on_hold\"}."}, s.updateProject)
}

func (s *Server) createProject(ctx context.Context, _ *mcp.CallToolRequest, in CreateProjectIn) (*mcp.CallToolResult, ProjectOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ProjectOut{}, err
	}
	p, err := s.cfg.Projects.Create(ctx, &project.CreateInput{Name: in.Name, Description: in.Description, Area: in.Area})
	if err != nil {
		return nil, ProjectOut{}, err
	}
	// Type is a GTD field set through Update, as the UI does. The area goes
	// in at creation, so an area-limited token never makes a project it
	// cannot see.
	if in.Type != "" {
		upd := &project.UpdateInput{Type: &in.Type}
		if p, err = s.cfg.Projects.Update(ctx, p.ID.Hex(), upd); err != nil {
			return nil, ProjectOut{}, err
		}
	}
	return nil, ProjectOut{Project: projectDetail(p)}, nil
}

func (s *Server) updateProject(ctx context.Context, _ *mcp.CallToolRequest, in UpdateProjectIn) (*mcp.CallToolResult, ProjectOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ProjectOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ProjectOut{}, err
	}
	p := idx.byKey(in.ProjectKey)
	if p == nil {
		return nil, ProjectOut{}, errx.NotFound("project not found: " + in.ProjectKey)
	}
	p, err = s.cfg.Projects.Update(ctx, p.ID.Hex(), &project.UpdateInput{
		Name: in.Name, Description: in.Description, Overview: in.Overview, Type: in.Type, Status: in.Status,
		Area: in.Area, ReviewEveryDays: in.ReviewEveryDays,
	})
	if err != nil {
		return nil, ProjectOut{}, err
	}
	return nil, ProjectOut{Project: projectDetail(p)}, nil
}

func (s *Server) getProject(ctx context.Context, _ *mcp.CallToolRequest, in GetProjectIn) (*mcp.CallToolResult, ProjectOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ProjectOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ProjectOut{}, err
	}
	p := idx.byKey(in.ProjectKey)
	if p == nil {
		return nil, ProjectOut{}, errx.NotFound("project not found: " + in.ProjectKey)
	}
	return nil, ProjectOut{Project: projectDetail(p)}, nil
}

// projectDetail fills in the defaults the model leaves empty, so agents
// always see an explicit type and status.
func projectDetail(p *projectmodel.Project) ProjectDetail {
	typ, status := p.Type, p.Status
	if typ == "" {
		typ = "parallel"
	}
	if status == "" {
		status = "active"
	}
	d := ProjectDetail{
		ProjectView: ProjectView{ID: p.ID.Hex(), Key: p.Key, Name: p.Name, Description: p.Description},
		Type:        typ, Status: status, Area: p.Area, Overview: p.Overview,
	}
	if p.OverviewUpdatedAt != nil {
		d.OverviewUpdatedAt = p.OverviewUpdatedAt.UTC().Format(time.RFC3339)
	}
	return d
}
