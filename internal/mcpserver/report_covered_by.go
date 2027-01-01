package mcpserver

import (
	"context"
	"fmt"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// CoveredByIn names a task that has a part of the reported work.
type CoveredByIn struct {
	TaskKey  string `json:"task_key" jsonschema:"another task of the same project, not a cancelled one"`
	What     string `json:"what" jsonschema:"the part of this task that it covers, max 500 characters"`
	Evidence string `json:"evidence,omitempty" jsonschema:"required for a done task: what shows that it is there, such as a commit, a test or a page; max 500 characters"`
}

// checkCovered looks up the tasks of a normalized report and stores their keys as they
// are. It writes nothing. What it checks is true now: who acts on the list later has to
// read the tasks again.
func (s *Server) checkCovered(ctx context.Context, t *taskmodel.Task, list []taskmodel.CoveredBy) error {
	for i := range list {
		c := &list[i]
		refuse := func(why string) error {
			return errx.Validation(fmt.Sprintf("covered_by %d: %s %s", i+1, c.TaskKey, why))
		}
		by, err := s.cfg.Tasks.GetByKey(ctx, c.TaskKey)
		if err != nil {
			return fmt.Errorf("covered_by %d: %s: %w", i+1, c.TaskKey, err)
		}
		switch status := by.WorkStatus(); {
		case by.ID == t.ID:
			return refuse("is this task itself")
		case by.ProjectID != t.ProjectID:
			return refuse("is a task of another project")
		case status == taskmodel.StatusCancelled:
			return refuse("is cancelled, so it covers nothing")
		case status == taskmodel.StatusDone && c.Evidence == "":
			return refuse("is done: say in evidence what shows that it has this part")
		}
		c.TaskKey = by.Key
	}
	return nil
}
