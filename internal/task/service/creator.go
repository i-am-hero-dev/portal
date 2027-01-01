package service

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// creator is who creates the task. The next occurrence of a repeating task is
// the system's: whoever closed the last one did not ask for it.
func creator(ctx context.Context, in *task.CreateInput) *model.Creator {
	if in.DatesCopied {
		return &model.Creator{ID: "repeat", Type: string(actor.TypeSystem), Name: "repeat"}
	}
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	return &model.Creator{ID: who.ID, Type: string(who.Type), Name: who.Name}
}
