// Package tasksearch is the global task search of the top bar: jump to a task
// by its key, or find tasks by words, from any page and on a phone.
//
// It does not rank anything itself. Word search is the same internal/search
// ranking behind the MCP tool search_tasks (keyword or hybrid with
// embeddings), fed with the same pool: tasks of projects the caller may see.
// Tenant and token areas are applied by the task and project services the
// caller's context goes through, exactly as for /t/:key and search_tasks.
package tasksearch

import (
	"context"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Tasks is what search needs from the task side. Every call is scoped to
// the tenant and the token areas in ctx, and none loads the whole working
// set: candidates come from the stored search words.
type Tasks interface {
	// GetByKey finds one task by key ("HERO-12"); task.ErrTaskNotFound when
	// there is none or it lies outside the caller's areas.
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
	Candidates(ctx context.Context, query string) ([]*taskmodel.Task, error)
	ByKeys(ctx context.Context, keys []string) ([]*taskmodel.Task, error)
}

// Projects is what search needs from the project service: the projects the
// caller can see, which also decides whose tasks may appear in a result.
type Projects interface {
	List(ctx context.Context) ([]*projectmodel.Project, error)
}

// Semantic gives the meaning-ranked part of a search without waiting for it:
// Lookup answers from what is stored, and on a miss starts the background
// ranking, which tells the page over the event stream when it is ready.
// Nil keeps keyword ranking only.
type Semantic interface {
	// Lookup returns the tasks ranked by meaning for q, best first, with
	// ready true when a stored ranking exists. While it is being made,
	// pending is the key of the live event that announces it.
	Lookup(ctx context.Context, q string) (tasks []*taskmodel.Task, ready bool, pending string)
}
