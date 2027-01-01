package service

import (
	"context"
	"strings"

	"iamhero.dev/internal/project/model"
	roommodel "iamhero.dev/internal/room/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// TaskGetter loads a task by key; the task service does, and it applies the
// token's areas, so a task outside them is NotFound (the rule get_task uses).
type TaskGetter interface {
	GetByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// ProjectLister lists the projects the caller can see (the rule list_projects
// uses).
type ProjectLister interface {
	List(ctx context.Context) ([]*model.Project, error)
}

// ProjectTaskResolver decides that a room exists when its project or task is
// visible to the caller. It creates nothing.
type ProjectTaskResolver struct {
	Tasks    TaskGetter
	Projects ProjectLister
}

// Resolve returns errx.NotFound unless the room's task or project is visible.
func (r ProjectTaskResolver) Resolve(ctx context.Context, ref roommodel.Ref) error {
	notFound := errx.NotFound("room not found: #" + ref.Name)
	if ref.IsTask {
		t, err := r.Tasks.GetByKey(ctx, ref.Name)
		if err != nil || !strings.EqualFold(t.Key, ref.Name) {
			// Any failure reads as "no such room": a storage error must not
			// let a post through, and the reason is not for the caller.
			return notFound
		}
		return nil
	}
	list, err := r.Projects.List(ctx)
	if err != nil {
		return err
	}
	for _, p := range list {
		if strings.EqualFold(p.Key, ref.Name) {
			return nil
		}
	}
	return notFound
}
