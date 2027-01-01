package service

import (
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// updatePanels describes which fragments consume the fields this update writes.
func updatePanels(in *task.UpdateInput, statusChanged bool, oldStatus, status string) []string {
	// The head shows the modification time.
	panels := []string{"head"}
	if in.Description != nil {
		panels = append(panels, "description", "review")
	}
	if in.Title != nil {
		panels = append(panels, "review", "dependency")
	}
	if in.Source != nil || in.ClearSource {
		panels = append(panels, "source")
	}
	if in.Links != nil {
		panels = append(panels, "links", "activity")
	}
	if in.DeferUntil != nil || in.DeferReason != nil || in.DueAt != nil || in.Flagged != nil || in.Repeat != nil || in.ClearRepeat || in.DependsOn != nil {
		panels = append(panels, "schedule")
	}
	if in.Hold != nil || in.LiftHold != nil {
		panels = append(panels, "head", "activity")
	}
	if statusChanged {
		panels = append(panels, "history", "activity", "review", "report")
		if model.IsClosed(status) || model.IsClosed(oldStatus) {
			panels = append(panels, "dependency")
		}
		if model.IsClosed(status) || model.IsClosed(oldStatus) { // a reopen brings ASK ME AGAIN back
			panels = append(panels, "questions")
		}
	}
	return panels
}
