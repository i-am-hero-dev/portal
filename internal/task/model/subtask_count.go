// Package model — subtask_count.go is the progress of a parent task.
package model

// SubtaskCount is how many direct subtasks a parent has and how many of them
// are done. Only direct children count: a grandchild is progress of its own
// parent, which is itself one subtask of the top task.
type SubtaskCount struct {
	Done  int `json:"done"`
	Total int `json:"total"`
}

// Add counts n subtasks that have the given status. It is the one place that
// decides what progress means, for the lists, the API and the task page
// alike: a cancelled subtask is dropped work, so it is left out of the total
// (otherwise "3/4" could never reach 4/4); done ones count in both numbers.
func (c *SubtaskCount) Add(status string, n int) {
	if status == StatusCancelled {
		return
	}
	c.Total += n
	if status == StatusDone {
		c.Done += n
	}
}
