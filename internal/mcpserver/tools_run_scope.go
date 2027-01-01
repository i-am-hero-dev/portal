package mcpserver

import (
	"context"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// RunScopeIO is one project of a task's run scope (HERO-286): an agent run
// on the task may read it, and with write also comment and create tasks
// there. The run's own task and its own project need no entry.
type RunScopeIO struct {
	Project string `json:"project" jsonschema:"project key such as MOCK"`
	Write   bool   `json:"write,omitempty" jsonschema:"also comment on and create tasks there; default read only"`
}

const updateRunScopeHint = ` run_scope replaces the extra projects an agent run on this task may reach (owner token only; [] clears): {"task_key":"HERO-12","run_scope":[{"project":"MOCK","write":true}]}.`

// setRunScope applies update_task's run_scope. Only the owner's own token
// may: a run token or an area-limited token widening a run's reach would
// let an agent grant itself access to other projects.
func (s *Server) setRunScope(ctx context.Context, taskID string, in []RunScopeIO) error {
	if err := requireOwnerTokenFor(ctx, "change a task's run scope"); err != nil {
		return err
	}
	ed, ok := s.cfg.Tasks.(task.RunScopeEditor)
	if !ok {
		return errx.Conflict("run scope is not available on this server")
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return err
	}
	exists := func(_ context.Context, key string) bool { return idx.byKey(key) != nil }
	_, err = ed.SetRunScope(ctx, taskID, runScopeEntries(in), exists)
	return err
}

func runScopeView(t *taskmodel.Task) []RunScopeIO {
	out := make([]RunScopeIO, 0, len(t.RunScope))
	for _, e := range t.RunScope {
		out = append(out, RunScopeIO(e))
	}
	return out
}

// checkRunScope runs setRunScope's checks without storing, so update_task
// can refuse the whole call before its first write.
func (s *Server) checkRunScope(ctx context.Context, in []RunScopeIO) error {
	ed, ok := s.cfg.Tasks.(task.RunScopeEditor)
	if !ok {
		return errx.Conflict("run scope is not available on this server")
	}
	idx, err := s.loadProjects(ctx)
	if err != nil {
		return err
	}
	exists := func(_ context.Context, key string) bool { return idx.byKey(key) != nil }
	return ed.CheckRunScope(ctx, runScopeEntries(in), exists)
}

// runScopeEntries converts the tool's entries to the model's.
func runScopeEntries(in []RunScopeIO) []taskmodel.RunScopeEntry {
	scope := make([]taskmodel.RunScopeEntry, 0, len(in))
	for _, e := range in {
		scope = append(scope, taskmodel.RunScopeEntry{Project: e.Project, Write: e.Write})
	}
	return scope
}
