// Package model — subtask_count.go is the progress of a parent task.
package model

// SubtaskCount is how many direct subtasks a parent has and how many of them
// are done. Only direct children count: a grandchild is progress of its own
// parent, which is itself one subtask of the top task.
type SubtaskCount struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}
