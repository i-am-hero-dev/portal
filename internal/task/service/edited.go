package service

import (
	"context"
	"reflect"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// markEdited sets EditedAt when the update changes the task and no run makes it.
func markEdited(ctx context.Context, old, t *model.Task) {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	if who.Type == actor.TypeSystem || actor.IsRunName(who.Name) || !edited(old, t) {
		return
	}
	now := utc.Now()
	t.EditedAt = &now
}

// edited compares the fields whose changes no history of the task keeps.
// Status, tags, links and scenarios have one.
func edited(old, t *model.Task) bool {
	fields := func(t *model.Task) []any {
		return []any{
			t.Title, t.Description, t.Type, t.Priority, t.AssigneeID, t.ParentTaskID, t.BlockedBy, t.DependsOn,
			t.DeferUntil, t.DeferReason, t.DueAt, t.Flagged, t.Repeat, t.HeldLog,
		}
	}
	return !reflect.DeepEqual(fields(old), fields(t))
}
