package views

import (
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// waitDeps are the tasks an open task depends on or is on hold for, open or
// not, as hex ids: its shown status changes with them, and nothing changes on
// the task itself then.
func waitDeps(t *model.Task) []string {
	if !t.CanBeHeld() {
		return nil
	}
	var ids []string
	for _, id := range t.DependsOn {
		ids = append(ids, id.Hex())
	}
	if h := t.HeldBy; h != nil && h.Kind == model.HeldTask {
		ids = append(ids, h.TaskID.Hex())
	}
	return ids
}

// waitTriggers refreshes a part of the page when one of these tasks is closed,
// opened again, renamed (its named push) or deleted (task-changed).
func waitTriggers(items ...TaskItem) string {
	s, seen := "", map[string]bool{}
	for i := range items {
		for _, id := range items[i].WaitDeps {
			if !seen[id] {
				seen[id] = true
				s += ", task-panel-dependency-" + id + " from:body, task-changed-" + id + " from:body"
			}
		}
	}
	return s
}

// PeekTriggers are the triggers of the head in the panel beside a list.
func PeekTriggers(t *TaskItem) string { 
	return HeadTriggers(t.ID) + waitTriggers(*t) + timeoutTrigger(utc.Now(), *t)
}
