// Package service — plan_review_helpers.go provides utility functions for
// plan review operations: complexity-to-priority mapping and subtask reindexing.
package service

import (
	"iamhero.dev/internal/agent/model"
)

// complexityToPriority maps plan complexity to task priority.
func complexityToPriority(c model.PlanComplexity) string {
	switch c {
	case model.ComplexityLow:
		return "low"
	case model.ComplexityMedium:
		return "medium"
	case model.ComplexityHigh:
		return "high"
	default:
		return "medium"
	}
}

// reindexSubtasks renumbers subtask orders sequentially (1, 2, 3, ...)
// and remaps all DependsOn references to use the new order numbers.
// Called after removing a subtask to maintain valid ordering.
func reindexSubtasks(subtasks []model.PlanSubtask) []model.PlanSubtask {
	if len(subtasks) == 0 {
		return subtasks
	}

	// Build old→new order mapping.
	orderMap := make(map[int]int, len(subtasks))
	for i, st := range subtasks {
		newOrder := i + 1
		orderMap[st.Order] = newOrder
		subtasks[i].Order = newOrder
	}

	// Remap DependsOn references to new order numbers.
	for i, st := range subtasks {
		if len(st.DependsOn) == 0 {
			continue
		}
		newDeps := make([]int, 0, len(st.DependsOn))
		for _, dep := range st.DependsOn {
			if newDep, ok := orderMap[dep]; ok {
				newDeps = append(newDeps, newDep)
			}
			// Skip deps that reference removed subtasks.
		}
		subtasks[i].DependsOn = newDeps
	}

	return subtasks
}
