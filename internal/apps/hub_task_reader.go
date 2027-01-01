package apps

import (
	"errors"

	orchsvc "iamhero.dev/internal/orchestrator/service"
	"iamhero.dev/internal/taskread"
)

// taskReader builds what holds a task back until its text was reviewed.
func taskReader(d *routeDeps, orch *orchsvc.Service) (*taskread.Service, error) {
	comments, ok := d.commentSvc.(taskread.Comments)
	if !ok {
		return nil, errors.New("the comment service takes no comment with an id")
	}
	return taskread.New(taskread.Config{Readings: d.readings, Tasks: d.taskSvc, Tiers: d.tierSvc, Comments: comments, On: orch.On})
}
