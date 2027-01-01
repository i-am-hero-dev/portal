// Package mcpserver — tools_read.go registers the read-only tools.
package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// readOnly marks tools that change nothing.
var readOnly = &mcp.ToolAnnotations{ReadOnlyHint: true}

func (s *Server) registerReadTools() {
	addTool(s.mcp, &mcp.Tool{
		Name: "list_projects", Description: "List the projects you can see, with their keys (use the key in other tools, e.g. project_key=HERO).", Annotations: readOnly,
	}, s.listProjects)
	addTool(s.mcp, &mcp.Tool{
		Name: "list_tasks",
		Description: "List tasks, optionally filtered by project key, status or tag (a parent tag such as \"errands\" includes nested ones such as \"errands/hardware\"). Descriptions are omitted; use get_task for details. " +
			"Several tasks at once: task_keys, and with_dependencies for everything they depend on (depends_on is always task keys). Status review or hold adds standing to each task: the last verdict with its commit and whether that is on production, open owner questions, @manual and @prod scenarios without an answer, hours since the last change. Who created what and when: created_by, created_after, created_before. " +
			"Example: {\"project_key\":\"HERO\",\"task_keys\":[\"HERO-12\",\"HERO-14\"],\"with_dependencies\":true} or {\"project_key\":\"HERO\",\"created_by\":\"agent\",\"created_after\":\"2026-12-24\"}.",
		Annotations: readOnly,
	}, s.listTasks)
	addTool(s.mcp, &mcp.Tool{
		Name: "get_task", Description: "Get one task by key (HERO-12), by its web link (https://iamhero.dev/tasks/<id>) or bare internal id; every task_key field accepts the same forms. When you take a task, \"view\":\"brief\" gives only what you need to read. \"view\":\"brief\" takes no comment options (comments, comments_limit, comments_before, comments_by): ask for those in a call without view. Returns description" +
			", source (where it came from: meeting, quote, offset), links (what to read), tags, dependencies, claim, agent_activity (liveness of the session working on it, when hooks are installed) and spend (what its runs and its share of sessions cost, USD at API list prices; partial=true means some part has no price). With \"comments\":true also the newest comments (no claim needed). Example: {\"task_key\":\"HERO-12\"} or {\"task_key\":\"HERO-12\",\"comments\":true,\"comments_limit\":5}.", Annotations: readOnly,
	}, s.getTask)
}

func (s *Server) listProjects(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, ListProjectsOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ListProjectsOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ListProjectsOut{}, err
	}
	out := ListProjectsOut{Projects: []ProjectView{}}
	for _, p := range idx {
		out.Projects = append(out.Projects, ProjectView{ID: p.ID.Hex(), Key: p.Key, Name: p.Name, Description: p.Description})
	}
	return nil, out, nil
}

func (s *Server) listTasks(ctx context.Context, _ *mcp.CallToolRequest, in ListTasksIn) (*mcp.CallToolResult, ListTasksOut, error) { //nolint:gocritic // the MCP SDK passes tool input by value
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ListTasksOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	made, err := s.createdFilter(ctx, &in)
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	if err = checkTaskKeys(&in); err != nil {
		return nil, ListTasksOut{}, err
	}
	if in.View != "" {
		return s.listView(ctx, &in, idx, made)
	}
	ids := make([]bson.ObjectID, 0, len(idx))
	if in.ProjectKey != "" {
		p := idx.byKey(in.ProjectKey)
		if p == nil {
			return nil, ListTasksOut{}, errx.NotFound("project not found: " + in.ProjectKey)
		}
		ids = append(ids, p.ID)
	} else {
		for _, p := range idx {
			ids = append(ids, p.ID)
		}
	}
	status := in.Status
	if len(in.TaskKeys) > 0 {
		status = "" // the way to a dependency may go through a task in another status
	}
	tasks, keys, err := s.taskSummaries(ctx, &task.SummaryFilter{ProjectIDs: ids, Status: status, Refs: namedAlone(&in)})
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	out := ListTasksOut{Tasks: []TaskView{}}
	if len(in.TaskKeys) > 0 {
		tasks, out.NotFound = pickTasks(tasks, in.TaskKeys, in.WithDependencies)
		if in.WithDependencies {
			out.NotFollowed = notFollowed(tasks, keys)
		}
	}
	var shown []*taskmodel.Task
	for _, t := range s.filterTier(ctx, tasks, in.Tier) {
		if matches(t, &in) && made.has(t) {
			v := s.view(ctx, t, idx, false)
			setLinkKeys(&v, t, keys)
			if made != nil || len(in.TaskKeys) > 0 {
				setCreated(&v, t)
			}
			out.Tasks, shown = append(out.Tasks, v), append(shown, t)
		}
	}
	if err = s.addWaits(ctx, in.Status, shown, out.Tasks); err != nil {
		return nil, ListTasksOut{}, err
	}
	return nil, out, nil
}

// matches applies the list_tasks filters.
func matches(t *taskmodel.Task, in *ListTasksIn) bool {
	if in.Status != "" && t.Status != in.Status {
		return false
	}
	if in.OpenOnly && taskmodel.IsClosed(t.Status) {
		return false
	}
	if in.Tag == "" {
		return true
	}
	// "errands" also matches "errands/hardware"; "person:anna" only that person.
	tag, err := taskmodel.ParseTagRef(in.Tag)
	if err != nil {
		return false
	}
	return taskmodel.HasTag(t.Tags, tag)
}

// listView evaluates a GTD view (all projects, subtasks included).
func (s *Server) listView(ctx context.Context, in *ListTasksIn, idx projectIndex, made *createdFilter) (*mcp.CallToolResult, ListTasksOut, error) {
	if s.cfg.GTD == nil {
		return nil, ListTasksOut{}, errx.Validation("views are not available")
	}
	f := gtd.Filter{View: in.View, Tag: in.Tag, Unclaimed: in.Unclaimed}
	if in.ProjectKey != "" {
		p := idx.byKey(in.ProjectKey)
		if p == nil {
			return nil, ListTasksOut{}, errx.NotFound("project not found: " + in.ProjectKey)
		}
		f.ProjectID = p.ID.Hex()
	}
	// The answer has no long texts or histories, so they are not read.
	snap, tasks, err := s.cfg.GTD.ListView(ctx, f)
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	if f.View == gtd.ViewAvailable {
		tasks = append(tasks, snap.Index.HeldBack(f)...)
	}
	tasks = s.filterTier(ctx, tasks, in.Tier)
	out := ListTasksOut{Tasks: make([]TaskView, 0, len(tasks))}
	var shown []*taskmodel.Task
	for _, t := range tasks {
		if !made.has(t) {
			continue
		}
		v := s.view(ctx, t, idx, false)
		if made != nil {
			setCreated(&v, t)
		} else if f.View == gtd.ViewAvailable {
			v.CreatedAt = t.CreatedAt.UTC().Format(time.RFC3339) // of one priority the oldest goes first
		}
		out.Tasks, shown = append(out.Tasks, v), append(shown, t)
	}
	s.addHolds(ctx, shown, out.Tasks)
	if f.View == gtd.ViewAvailable {
		heldLast(out.Tasks)
	}
	return nil, out, nil
}
