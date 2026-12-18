// Package mcpserver — tools_create.go: create_task.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/errx"
)

func (s *Server) createTask(ctx context.Context, _ *mcp.CallToolRequest, in CreateTaskIn) (*mcp.CallToolResult, TaskOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksWrite); err != nil {
		return nil, TaskOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, TaskOut{}, err
	}
	p := idx.byKey(in.ProjectKey)
	if p == nil {
		return nil, TaskOut{}, errx.NotFound("project not found: " + in.ProjectKey)
	}
	src, err := s.checkedSource(ctx, in.Source, in.Links)
	if err != nil {
		return nil, TaskOut{}, err
	}
	create := &task.CreateInput{
		ProjectID: p.ID.Hex(), Title: in.Title, Description: in.Description, Type: in.Type, Priority: in.Priority,
		DeferUntil: in.DeferUntil, DueAt: in.DueAt, Flagged: in.Flagged, AssigneeID: in.Assignee, Links: toModelLinks(in.Links), Source: src,
		SecretTaint: s.secretTaint(ctx), OwnerAsked: in.OwnerAsked,
	}
	if in.ParentKey != "" {
		parent, pErr := s.cfg.Tasks.GetByKey(ctx, in.ParentKey)
		if pErr != nil {
			return nil, TaskOut{}, pErr
		}
		create.ParentTaskID = parent.ID.Hex()
	}
	// Resolve dependencies before creating, so an unknown key fails the
	// call instead of leaving a task without them.
	deps, err := s.resolveKeys(ctx, in.DependsOn)
	if err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.Create(ctx, create)
	if err != nil {
		return nil, TaskOut{}, err
	}
	if len(deps) > 0 {
		if _, err := s.cfg.Tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{DependsOn: deps}); err != nil {
			return nil, TaskOut{}, err
		}
	}
	// Every tag is tried: the valid ones are set, the refused ones are named
	// together at the end (HERO-179 review: stopping at the first dropped
	// the rest). A failure that is not a refusal (the database) is not
	// dressed up as one.
	var refused []string
	for _, raw := range in.Tags {
		key, value, _ := strings.Cut(raw, ":")
		if _, err := s.cfg.Tasks.SetTag(ctx, t.ID.Hex(), key, value); err != nil {
			var xe *errx.Error
			if !errors.As(err, &xe) || xe.Kind() == errx.KindInternal {
				return nil, TaskOut{}, fmt.Errorf("task %s was created, but setting tag %s failed: %w", t.Key, raw, err)
			}
			refused = append(refused, raw+" ("+err.Error()+")")
		}
	}
	if len(in.Scenarios) > 0 {
		if err := s.setScenarios(ctx, t.ID.Hex(), newScenarios(in.Scenarios)); err != nil {
			return nil, TaskOut{}, createdButScenarios(t.Key, err)
		}
	}
	if len(refused) > 0 {
		// The task exists already: say so, or the agent creates it again.
		return nil, TaskOut{}, errx.Validation(fmt.Sprintf("task %s was created with its other tags, but these were refused: %s; fix them with set_tag, do not create the task again", t.Key, strings.Join(refused, "; ")))
	}
	return s.taskOut(ctx, t.Key)
}
