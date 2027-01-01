package taskread_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmocks "iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/internal/taskread/mocks"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

// rig is the service over mocks. The project has the tiers fix, which lets a task go
// without a reading, and runtime, which does not unless exempt says so.
type rig struct {
	svc      *taskread.Service
	readings *taskmocks.Readings
	tasks    *mocks.Tasks
	tiers    *mocks.Tiers
	comments *mocks.Comments
	// on is the orchestrator of the project, exempt the owner's new set.
	on, exempt bool
	// task is WORK-1 as it is stored.
	task *model.Task
}

func newRig(t *testing.T) *rig {
	t.Helper()
	r := &rig{
		readings: taskmocks.NewReadings(t), tasks: mocks.NewTasks(t), tiers: mocks.NewTiers(t), comments: mocks.NewComments(t), on: true,
		task: &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "WORK-1", Title: "work task", Description: "the scope", Status: model.StatusTodo},
	}
	r.tiers.EXPECT().Active(mock.Anything, r.task.ProjectID).RunAndReturn(r.active).Maybe()
	svc, err := taskread.New(taskread.Config{
		Readings: r.readings, Tasks: r.tasks, Tiers: r.tiers, Comments: r.comments,
		On: r.isOn,
	})
	require.NoError(t, err)
	r.svc = svc
	return r
}

// read is a reading of the text that the task has now.
func (r *rig) read(outcome string) *model.Reading {
	return &model.Reading{ID: bson.NewObjectID(), Hash: r.task.TextHash(), SessionID: "codex-reader", Outcome: outcome, ExpiresAt: utc.Now().Add(time.Hour)}
}

// predicted is the tier that the predictor, or a reader, gave the task.
func predicted(name string, byReader bool) *tasktier.Values {
	return &tasktier.Values{Predicted: name, PredictedByReader: byReader}
}

func (r *rig) isOn(context.Context, bson.ObjectID) (bool, error) { return r.on, nil }

func (r *rig) active(context.Context, bson.ObjectID) (tasktier.Active, error) {
	return tasktier.Active{Version: "v1", Set: tasktier.Set{{Name: "fix", NoArchitect: true}, {Name: "runtime", NoArchitect: r.exempt}}}, nil
}
