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
	"time"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Tasks is what search needs from the task service. Both calls are scoped to
// the tenant and the token areas in ctx.
type Tasks interface {
	// GetByKey finds one task by key ("HERO-12"); task.ErrTaskNotFound when
	// there is none or it lies outside the caller's areas.
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
	// WorkingSet returns open tasks plus those closed since doneSince
	// (the zero time = closed at any time).
	WorkingSet(ctx context.Context, doneSince time.Time) ([]*taskmodel.Task, error)
}

// Projects is what search needs from the project service: the projects the
// caller can see, which also decides whose tasks may appear in a result.
type Projects interface {
	List(ctx context.Context) ([]*projectmodel.Project, error)
}

// Embeddings turns on semantic ranking. It is the same interface the MCP
// server takes for search_tasks; nil keeps keyword ranking.
type Embeddings interface {
	// Vectors returns the task vectors there are now and queues missing ones.
	Vectors(ctx context.Context, tasks []*taskmodel.Task) map[string][]float32
	// Query embeds the search text; nil when no endpoint answered in time.
	Query(ctx context.Context, q string) []float32
}
