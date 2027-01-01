package service

import (
	"context"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/runner/tags"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/areascope"
)

// allowStart lets r start a session when none is live at its time. A start
// runs an agent on somebody's computer with a text written earlier, so it
// takes a signed-in person: an API token, which an agent may hold, has none.
func allowStart(ctx context.Context, t *taskmodel.Task, r *model.Reminder) error {
	person := actor.Person(ctx)
	switch {
	case person == "" || areascope.From(ctx) != nil:
		return reminder.ErrStartByPerson
	case !r.IsOneTime():
		return reminder.ErrStartOnce
	case r.Cwd == "" || r.Machine == "":
		return reminder.ErrStartNoFolder
	case !tags.IsAgentTask(t):
		return reminder.ErrStartNotAgent
	}
	r.StartIfNone, r.StartBy = true, person
	return nil
}
