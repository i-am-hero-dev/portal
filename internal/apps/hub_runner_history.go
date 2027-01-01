package apps

import (
	runnersvc "iamhero.dev/internal/runner/service"
	tasksvc "iamhero.dev/internal/task/service"
)

// The runs find the history of a description on the task service: without it a
// review after a back would never say that the description changed.
var _ runnersvc.DescriptionHistory = (*tasksvc.TaskService)(nil)
