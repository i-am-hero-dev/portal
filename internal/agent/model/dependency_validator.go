// Package model — dependency_validator.go provides cycle detection and
// topological sorting for plan subtask dependencies. Uses Kahn's algorithm
// (BFS-based) for O(V+E) performance and deterministic ordering.
// Lives in the model package to avoid import cycles between service,
// activities, and workflows packages.
package model

import (
	"fmt"

	"iamhero.dev/pkg/errx"
)

// ValidateDependencies checks that subtask dependencies are valid:
// no self-references, no forward references, no circular dependencies,
// and all DependsOn references point to existing order numbers.
func ValidateDependencies(subtasks []PlanSubtask) error {
	if len(subtasks) == 0 {
		return nil
	}

	orderSet := make(map[int]bool, len(subtasks))
	for _, st := range subtasks {
		orderSet[st.Order] = true
	}

	for _, st := range subtasks {
		for _, dep := range st.DependsOn {
			if dep == st.Order {
				return errx.Validation(fmt.Sprintf("subtask %d: self-dependency", st.Order))
			}
			if !orderSet[dep] {
				return errx.Validation(fmt.Sprintf("subtask %d: depends on non-existent order %d", st.Order, dep))
			}
			if dep >= st.Order {
				return errx.Validation(fmt.Sprintf("subtask %d: forward reference to order %d", st.Order, dep))
			}
		}
	}

	// Full cycle detection via Kahn's algorithm.
	_, err := TopologicalSort(subtasks)
	return err
}

// TopologicalSort returns subtasks in a valid execution order using Kahn's
// algorithm (BFS-based). Returns an error if a cycle is detected.
// The algorithm:
//  1. Build adjacency list and compute in-degree for each node.
//  2. Enqueue all nodes with in-degree 0.
//  3. Process queue: dequeue node, append to result, decrement in-degree of neighbors.
//  4. If result length != node count, a cycle exists.
func TopologicalSort(subtasks []PlanSubtask) ([]PlanSubtask, error) {
	if len(subtasks) == 0 {
		return nil, nil
	}

	byOrder := make(map[int]*PlanSubtask, len(subtasks))
	for i := range subtasks {
		byOrder[subtasks[i].Order] = &subtasks[i]
	}

	adj := make(map[int][]int, len(subtasks))
	inDegree := make(map[int]int, len(subtasks))

	for _, st := range subtasks {
		inDegree[st.Order] = 0
	}
	for _, st := range subtasks {
		for _, dep := range st.DependsOn {
			adj[dep] = append(adj[dep], st.Order)
			inDegree[st.Order]++
		}
	}

	queue := make([]int, 0, len(subtasks))
	for _, st := range subtasks {
		if inDegree[st.Order] == 0 {
			queue = append(queue, st.Order)
		}
	}

	sorted := make([]PlanSubtask, 0, len(subtasks))
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		sorted = append(sorted, *byOrder[node])

		for _, neighbor := range adj[node] {
			inDegree[neighbor]--
			if inDegree[neighbor] == 0 {
				queue = append(queue, neighbor)
			}
		}
	}

	if len(sorted) != len(subtasks) {
		return nil, errx.Validation("circular dependency detected in subtask plan")
	}

	return sorted, nil
}
