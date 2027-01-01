// Package mcpserver — tools_project.go lets agents create and change
// projects (the key is derived from the name, as in the UI).
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.uber.org/zap"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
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
	// PRD is the owner's product document: why the project exists, its
	// users, how it earns, goals and non-goals. Agents read it before they
	// create tasks; only the owner changes it (Goals page). PRDUpdatedAt is RFC3339.
	PRD          string `json:"prd,omitempty"`
	PRDUpdatedAt string `json:"prd_updated_at,omitempty"`
	// PRDOrigin says where the PRD in force came from: who saved it, when,
	// and the version note ("accepted draft from <agent>: <its note>" when the
	// owner accepted a proposed draft). It carries no chat text. get_project only.
	PRDOrigin *PRDOriginOut `json:"prd_origin,omitempty"`
	// TaskTiers is the task tier set in force for the project: its source
	// (user, project or the default repo's .iamhero/tier.yaml), version and
	// tiers. Set by get_project only.
	TaskTiers *TaskTiersOut `json:"task_tiers,omitempty"`
	// Settings are the project's run and review settings. Set by get_project only.
	Settings *ProjectSettingsOut `json:"settings,omitempty"`
	// Pace is how the project is doing, this week and the one before. Set by get_project only.
	Pace *ProjectPaceOut `json:"pace,omitempty"`
}

// GetProjectIn is the get_project input.
type GetProjectIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
}

func (s *Server) registerProjectTools() {
	addTool(s.mcp, &mcp.Tool{Name: "create_project", Description: "Create a project; its key (used in task keys like HERO-12) is derived from the name. Example: {\"name\":\"Pump station\",\"type\":\"sequential\",\"area\":\"Home\"}."}, s.createProject)
	addTool(s.mcp, &mcp.Tool{Name: "get_project", Description: "Get one project with its description, overview (current state, with overview_updated_at) and prd: the owner's product document (why the project exists, users, revenue, goals, non-goals). Read the prd before you create tasks in the project; only the owner changes it. Also task_tiers: the task tier set in force (flags, source, version, gates switch) " +
		"and settings (review_every_hand_over, auto_merge, required_checks, default_repo, run_mode, pipeline), both read-only, and pace: time to production, share of repairs and what was taken back, this week and the week before, with what is over the project's limits. Example: {\"project_key\":\"HERO\"}.", Annotations: readOnly}, s.getProject)
	if s.cfg.PRD != nil {
		addTool(s.mcp, &mcp.Tool{Name: "propose_prd", Description: "Propose a new PRD for a project: the full markdown text plus a short note on what changed. It becomes a draft the owner accepts or rejects on the project's Goals page; the PRD itself does not change until then, and a newer proposal replaces an older one. Example: {\"project_key\":\"DEMO\",\"prd\":\"## Why it exists\\n…\",\"note\":\"added users and revenue\"}."}, s.proposePRD)
	}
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
	d := projectDetail(p)
	d.TaskTiers = s.taskTiers(ctx, p.ID)
	d.PRDOrigin = s.prdOrigin(ctx, p)
	d.Settings = s.projectSettings(ctx, p.ID)
	d.Pace = s.projectPace(ctx, p)
	return nil, ProjectOut{Project: d}, nil
}

// PRDOriginOut is the newest saved version of the PRD.
type PRDOriginOut struct {
	// SavedAt is RFC3339; SavedByType is "user" for the owner (also when the
	// owner accepted an agent's draft: the reason names the draft's author).
	SavedAt     string `json:"saved_at"`
	SavedByType string `json:"saved_by_type"`
	SavedBy     string `json:"saved_by,omitempty"`
	Reason      string `json:"reason,omitempty"`
}

// prdOrigin reads the newest PRD version of a project that has a PRD. A
// failed read only leaves the field out and is logged: the PRD itself is
// already in the answer.
func (s *Server) prdOrigin(ctx context.Context, p *projectmodel.Project) *PRDOriginOut {
	if p.PRD == "" || s.cfg.PRD == nil {
		return nil
	}
	v, err := s.cfg.PRD.LatestPRDVersion(ctx, p.ID.Hex())
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("prd origin not read", zap.String("project", p.Key), zap.Error(err))
		return nil
	}
	if v == nil {
		return nil
	}
	return &PRDOriginOut{
		SavedAt: v.ChangedAt.UTC().Format(time.RFC3339), SavedByType: v.AuthorType, SavedBy: v.AuthorName, Reason: v.Reason,
	}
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
	d.PRD = p.PRD
	if p.PRDUpdatedAt != nil {
		d.PRDUpdatedAt = p.PRDUpdatedAt.UTC().Format(time.RFC3339)
	}
	return d
}
