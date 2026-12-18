// Package mcpserver — tools_read.go registers the read-only tools.
package mcpserver

import (
	"context"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/gtd"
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
		Name:        "list_tasks",
		Description: "List tasks, optionally filtered by project key, status or tag (a parent tag such as \"errands\" includes nested ones such as \"errands/hardware\"). Descriptions are omitted; use get_task for details.",
		Annotations: readOnly,
	}, s.listTasks)
	addTool(s.mcp, &mcp.Tool{
		Name: "get_task", Description: "Get one task by key (HERO-12), by its web link (https://iamhero.dev/tasks/<id>) or bare internal id; every task_key field accepts the same forms. Returns description" +
			", source (where it came from: meeting, quote, offset), links (what to read), tags, dependencies, claim and agent_activity (liveness of the session working on it, when hooks are installed). With \"comments\":true also the newest comments (no claim needed). Example: {\"task_key\":\"HERO-12\"} or {\"task_key\":\"HERO-12\",\"comments\":true,\"comments_limit\":5}.", Annotations: readOnly,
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

func (s *Server) listTasks(ctx context.Context, _ *mcp.CallToolRequest, in ListTasksIn) (*mcp.CallToolResult, ListTasksOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, ListTasksOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	if in.View != "" {
		return s.listView(ctx, in, idx)
	}
	projectIDs := make([]string, 0, len(idx))
	if in.ProjectKey != "" {
		p := idx.byKey(in.ProjectKey)
		if p == nil {
			return nil, ListTasksOut{}, errx.NotFound("project not found: " + in.ProjectKey)
		}
		projectIDs = append(projectIDs, p.ID.Hex())
	} else {
		for id := range idx {
			projectIDs = append(projectIDs, id)
		}
	}
	out := ListTasksOut{Tasks: []TaskView{}}
	for _, pid := range projectIDs {
		tasks, err := s.listProject(ctx, pid)
		if err != nil {
			return nil, ListTasksOut{}, err
		}
		keys := make(map[bson.ObjectID]string, len(tasks)) // parent keys without a lookup each
		for _, t := range tasks {
			keys[t.ID] = t.Key
		}
		tasks = s.filterTier(ctx, tasks, in.Tier)
		for _, t := range tasks {
			if matches(t, in) {
				v := s.view(ctx, t, idx, false)
				if t.ParentTaskID != nil {
					v.ParentKey = keys[*t.ParentTaskID]
				}
				out.Tasks = append(out.Tasks, v)
			}
		}
	}
	return nil, out, nil
}

// matches applies the list_tasks filters.
func matches(t *taskmodel.Task, in ListTasksIn) bool {
	if in.Status != "" && t.Status != in.Status {
		return false
	}
	if in.OpenOnly && taskmodel.IsClosed(t.Status) {
		return false
	}
	if in.Tag == "" {
		return true
	}
	// "errands" also matches "errands/hardware"; "person:sasha" only that person.
	tag, err := taskmodel.ParseTagRef(in.Tag)
	if err != nil {
		return false
	}
	return taskmodel.HasTag(t.Tags, tag)
}

func (s *Server) getTask(ctx context.Context, _ *mcp.CallToolRequest, in GetTaskIn) (*mcp.CallToolResult, TaskOut, error) {
	if err := requireScope(ctx, model.ScopeTasksRead); err != nil {
		return nil, TaskOut{}, err
	}
	// Validate before loading, so a bad limit is a 422 and not half a reply.
	limit, err := commentsLimit(in.CommentsLimit)
	if err != nil {
		return nil, TaskOut{}, err
	}
	res, out, err := s.taskOut(ctx, in.TaskKey)
	if err != nil {
		return res, out, err
	}
	// Related lists other tasks by title: not for a run token, which may
	// see only its own task (HERO-165).
	if tok := tokenhandlers.TokenFromContext(ctx); tok == nil || !tok.IsRun() {
		if t, gerr := s.cfg.Tasks.GetByKey(ctx, in.TaskKey); gerr == nil {
			out.Related = s.related(ctx, t)
		}
	}
	out.Run = s.latestRun(ctx, out.Task.ID)
	if out.Reviews, err = s.taskReviews(ctx, out.Task.ID); err != nil {
		return nil, TaskOut{}, err
	}
	if in.Comments {
		// out.Task.ID comes from the area-scoped load above.
		if out.Comments, err = s.taskComments(ctx, out.Task.ID, limit); err != nil {
			return nil, TaskOut{}, err
		}
	}
	return res, out, nil
}

// taskOut loads a task by key and returns its detailed view.
func (s *Server) taskOut(ctx context.Context, key string) (*mcp.CallToolResult, TaskOut, error) {
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return nil, TaskOut{}, err
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return nil, TaskOut{}, err
	}
	return nil, TaskOut{Task: s.view(ctx, t, idx, true)}, nil
}

// listView evaluates a GTD view (all projects, subtasks included).
func (s *Server) listView(ctx context.Context, in ListTasksIn, idx projectIndex) (*mcp.CallToolResult, ListTasksOut, error) {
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
	_, tasks, err := s.cfg.GTD.View(ctx, f)
	if err != nil {
		return nil, ListTasksOut{}, err
	}
	tasks = s.filterTier(ctx, tasks, in.Tier)
	out := ListTasksOut{Tasks: make([]TaskView, 0, len(tasks))}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, s.view(ctx, t, idx, false))
	}
	return nil, out, nil
}

// allTasks lists a project's tasks with subtasks (the task service has it).
type allTasks interface {
	ListAll(ctx context.Context, projectID string) ([]*taskmodel.Task, error)
}

// listProject is every task of a project, subtasks included: a status or
// tag filter must find a subtask such as HERO-157 too, not only top-level
// tasks (list_tasks returned [] for in_progress while subtasks were).
func (s *Server) listProject(ctx context.Context, pid string) ([]*taskmodel.Task, error) {
	if a, ok := s.cfg.Tasks.(allTasks); ok {
		return a.ListAll(ctx, pid)
	}
	return s.cfg.Tasks.List(ctx, pid)
}
