package assignnotify

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/pkg/actor"
)

// Decide says whether a task change notifies someone, and what. The rules, in
// the owner's words: only tasks with an assignee notify; your own actions never
// notify you; an agent's progress comments do not (an agent writes many, and
// the status moves already tell the story).
//
// "Your own" is known only for a signed-in person (actor.Person). An API token
// has no person behind it, so what an agent does to your task always counts as
// somebody else's action.
func Decide(ctx context.Context, c task.Change) (Notice, bool) {
	t := c.Task
	if t == nil || t.AssigneeID == nil || *t.AssigneeID == "" {
		return Notice{}, false
	}
	assignee := *t.AssigneeID
	if actor.Person(ctx) == assignee {
		return Notice{}, false
	}
	n := Notice{AssigneeID: assignee, TenantID: t.TenantID, TaskKey: t.Key, Title: t.Title}
	switch c.Kind {
	case task.ChangeAssignee:
		n.Kind = KindAssigned
	case task.ChangeStatus:
		n.Kind, n.Detail = KindStatus, c.To
	case task.ChangeComment:
		if a, ok := actor.Explicit(ctx); ok && a.Type != actor.TypeUser {
			return Notice{}, false
		}
		n.Kind = KindComment
	default:
		return Notice{}, false
	}
	return n, true
}
