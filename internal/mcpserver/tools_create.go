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
	taskmodel "iamhero.dev/internal/task/model"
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
	src, err := s.checkedSource(ctx, in.Source, in.Links, nil)
	if err != nil {
		return nil, TaskOut{}, err
	}
	description, err := s.withFailures(ctx, &in)
	if err != nil {
		return nil, TaskOut{}, err
	}
	create := &task.CreateInput{
		ProjectID: p.ID.Hex(), Title: in.Title, Description: description, Type: in.Type, Priority: in.Priority,
		DeferUntil: in.DeferUntil, DeferReason: in.DeferReason, DueAt: in.DueAt, Flagged: in.Flagged, AssigneeID: in.Assignee, Links: toModelLinks(in.Links), Source: src,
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
	as, note, err := s.asCreator(ctx, in.SessionID)
	if err != nil {
		return nil, TaskOut{}, err
	}
	var warning string
	create.Description, warning, err = s.checkSimilar(ctx, &in, &taskmodel.Task{ProjectID: p.ID, Title: in.Title, Description: description}, idx)
	if err != nil {
		return nil, TaskOut{}, err
	}
	t, err := s.cfg.Tasks.Create(as, create)
	if err != nil {
		return nil, TaskOut{}, err
	}
	// From here the task exists: an error keeps the warning that the answer would have had.
	failed := func(err error) (*mcp.CallToolResult, TaskOut, error) {
		if warning != "" {
			err = fmt.Errorf("%w. %s", err, warning)
		}
		return nil, TaskOut{}, err
	}
	if len(deps) > 0 {
		if _, err = s.cfg.Tasks.Update(ctx, t.ID.Hex(), &task.UpdateInput{DependsOn: deps}); err != nil {
			return failed(err)
		}
	}
	// Every tag is tried: the valid ones are set, the refused ones are named
	// together at the end (HERO-179 review: stopping at the first dropped
	// the rest). A failure that is not a refusal (the database) is not
	// dressed up as one.
	var refused []string
	for _, raw := range in.Tags {
		key, value, _ := strings.Cut(raw, ":")
		if _, err = s.cfg.Tasks.SetTag(ctx, t.ID.Hex(), key, value); err != nil {
			var xe *errx.Error
			if !errors.As(err, &xe) || xe.Kind() == errx.KindInternal {
				return failed(fmt.Errorf("task %s was created, but setting tag %s failed: %w", t.Key, raw, err))
			}
			refused = append(refused, raw+" ("+err.Error()+")")
		}
	}
	if len(in.Scenarios) > 0 {
		if err = s.setScenarios(ctx, t.ID.Hex(), newScenarios(in.Scenarios)); err != nil {
			return failed(createdButScenarios(t.Key, err))
		}
	}
	if len(refused) > 0 {
		// The task exists already: say so, or the agent creates it again.
		return failed(errx.Validation(fmt.Sprintf("task %s was created with its other tags, but these were refused: %s; fix them with set_tag, do not create the task again", t.Key, strings.Join(refused, "; "))))
	}
	_, out, err := s.taskOut(ctx, t.Key)
	out.SessionNote = note
	out.DuplicateWarning = warning
	return nil, out, err
}
