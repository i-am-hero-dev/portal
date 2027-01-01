// Package mcpserver — tools_work_in_flight.go: the work_in_flight tool.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func (s *Server) workInFlight(ctx context.Context, _ *mcp.CallToolRequest, in WorkInFlightIn) (*mcp.CallToolResult, WorkInFlightOut, error) {
	if err := requireScope(ctx, tokenmodel.ScopeTasksRead); err != nil {
		return nil, WorkInFlightOut{}, err
	}
	projectID := ""
	if in.ProjectKey != "" {
		idx, err := s.loadProjects(ctx)
		if err != nil {
			return nil, WorkInFlightOut{}, err
		}
		p := idx.byKey(in.ProjectKey)
		if p == nil {
			return nil, WorkInFlightOut{}, errx.NotFound("project not found: " + in.ProjectKey)
		}
		projectID = p.ID.Hex()
	}
	tasks, err := s.cfg.Handoffs.InFlight(ctx, projectID)
	if err != nil {
		return nil, WorkInFlightOut{}, err
	}
	out := WorkInFlightOut{Tasks: make([]InFlightView, 0, len(tasks))}
	now := utc.Now()
	listed := make([]*taskmodel.Task, 0, len(tasks)) // those of out.Tasks, in the same order
	for _, t := range tasks {
		v := inFlightView(t)
		if v.Assignment != nil && !t.Assignment.ActiveAt(now) { // it is in the list of the ended ones
			v.Assignment = nil
		}
		if v.Assignment != nil || v.ReviewInProgress != nil {
			out.Tasks, listed = append(out.Tasks, v), append(listed, t)
		}
	}
	out.Cut = len(tasks) >= task.MaxInFlight // some may be missing, also when expired ones were left out
	ended, err := s.cfg.Handoffs.Ended(ctx, projectID)
	if err != nil {
		return nil, WorkInFlightOut{}, err
	}
	if out.Ended, err = s.endedViews(ctx, ended); err != nil {
		return nil, WorkInFlightOut{}, err
	}
	if err = s.markBusy(ctx, listed, out.Tasks); err != nil {
		return nil, WorkInFlightOut{}, err
	}
	out.LimitWaits, err = s.limitWaitsOf(ctx, in.ProjectKey)
	return nil, out, err
}
