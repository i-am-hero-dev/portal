// Package mcpserver — tools_prd.go lets an agent session (the goals
// interview) propose a project PRD. The owner accepts it on the Goals page;
// agents have no tool that writes the PRD directly.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/errx"
)

// ProposePRDIn is the propose_prd input.
type ProposePRDIn struct {
	ProjectKey string `json:"project_key" jsonschema:"project key such as HERO"`
	PRD        string `json:"prd" jsonschema:"the full proposed PRD, markdown (not a patch)"`
	Note       string `json:"note,omitempty" jsonschema:"what changed and why, shown to the owner; up to 300 characters"`
}

// ProposePRDOut is the propose_prd result.
type ProposePRDOut struct {
	ProjectKey string `json:"project_key"`
	// Status is always "draft": the owner still has to accept it.
	Status string `json:"status"`
	// GoalsURL is the page where the owner reviews the draft.
	GoalsURL string `json:"goals_url"`
}

func (s *Server) proposePRD(ctx context.Context, _ *mcp.CallToolRequest, in ProposePRDIn) (*mcp.CallToolResult, ProposePRDOut, error) {
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, ProposePRDOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ProposePRDOut{}, err
	}
	p := idx.byKey(in.ProjectKey)
	if p == nil {
		return nil, ProposePRDOut{}, errx.NotFound("project not found: " + in.ProjectKey)
	}
	if _, err := s.cfg.PRD.ProposePRD(ctx, p.ID.Hex(), in.PRD, in.Note); err != nil {
		return nil, ProposePRDOut{}, err
	}
	return nil, ProposePRDOut{
		ProjectKey: p.Key, Status: "draft",
		GoalsURL: s.cfg.BaseURL + "/projects/" + p.ID.Hex() + "/goals",
	}, nil
}
