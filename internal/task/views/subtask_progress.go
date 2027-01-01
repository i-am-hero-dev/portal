package views

import "iamhero.dev/internal/task/model"

// subtaskCount is the progress of the subtasks on the task page. It uses the
// same rule as the counts on the lists (model.SubtaskCount.Add): a cancelled
// subtask is left out of the total, so both places show the same numbers.
func subtaskCount(subtasks []TaskItem) model.SubtaskCount {
	var c model.SubtaskCount
	for i := range subtasks {
		c.Add(subtasks[i].Status, 1)
	}
	return c
}
