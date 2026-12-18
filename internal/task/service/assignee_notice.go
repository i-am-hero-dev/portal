package service

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// assigneeOf is the assignee's user id, "" when unassigned.
func assigneeOf(t *model.Task) string {
	if t.AssigneeID == nil {
		return ""
	}
	return *t.AssigneeID
}

// announceAssignee tells the watchers that the task now has another
// assignee, and publishes the event outgoing webhooks can subscribe to. It
// stays silent when the assignee did not change or was cleared: an
// unassignment has nobody to tell. Whether the new assignee is actually
// notified (not when they assigned it to themselves) is the watcher's rule.
func (s *TaskService) announceAssignee(ctx context.Context, t *model.Task, before string) {
	now := assigneeOf(t)
	if now == "" || now == before {
		return
	}
	s.publishEvent(ctx, "task.assigned", t.TenantID, map[string]string{
		"id": t.ID.Hex(), "key": t.Key, "assigneeID": now, "previousAssigneeID": before,
	})
	notify(ctx, s.watcher, task.Change{TaskID: t.ID, Kind: task.ChangeAssignee, To: now, Task: t})
}
