package views

// doneCount counts finished subtasks for the progress bar on the task page.
func doneCount(subtasks []TaskItem) int {
	n := 0
	for i := range subtasks {
		if subtasks[i].Status == "done" {
			n++
		}
	}
	return n
}
