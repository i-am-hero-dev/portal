package mcpserver_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/gtd"
	"iamhero.dev/internal/mcpserver/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// Status hold becomes a hold that says what it waits for, never a move of the workflow;
// a lift and a cancel pass their words on, and a refusal is said.
func TestMCP_UpdateTaskHolds(t *testing.T) {
	for name, c := range map[string]struct {
		args   map[string]any
		takes  func(*task.UpdateInput) bool
		refuse error
	}{
		"a hold": {
			args: map[string]any{"status": "hold", "reason": "a day of logs", "hold_kind": "prod_window", "hold_until": "2099-01-01"},
			takes: func(in *task.UpdateInput) bool {
				return in.Status == nil && in.Reason == nil && *in.Hold == task.HoldInput{Kind: "prod_window", Text: "a day of logs", Until: "2099-01-01"}
			},
		},
		"a hold on a task": {
			args:  map[string]any{"status": "hold", "hold_kind": "task", "hold_ref": "WORK-2"},
			takes: func(in *task.UpdateInput) bool { return *in.Hold == task.HoldInput{Kind: "task", Ref: "WORK-2"} },
		},
		"a lift": {
			args:  map[string]any{"lift_hold": "read the old file"},
			takes: func(in *task.UpdateInput) bool { return in.Hold == nil && *in.LiftHold == "read the old file" },
		},
		"a cancel": {
			args: map[string]any{"status": "cancelled", "reason": "duplicate"},
			takes: func(in *task.UpdateInput) bool {
				return in.Hold == nil && *in.Status == "cancelled" && *in.Reason == "duplicate"
			},
		},
		"refused": {args: map[string]any{"status": "hold"}, takes: func(in *task.UpdateInput) bool { return in.Hold != nil }, refuse: task.ErrHoldText},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.args["task_key"] = "WORK-1"
			if c.refuse == nil {
				r.updates(r.work, c.takes, nil)
				r.serve().must("update_task", c.args)
				return
			}
			r.tasks.Service.EXPECT().Update(mock.Anything, r.work.ID.Hex(), mock.MatchedBy(c.takes)).Return(nil, c.refuse).Once()
			assert.Contains(t, r.serve().refused("update_task", c.args), "what the task waits for")
		})
	}
}

// get_task says what a task waits for, what an ok still waits for and who held or lifted
// it; without the reasons it says only that it waits.
func TestMCP_GetTaskShowsTheHold(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		held   *task.Held
		broken bool
		want   []string
	}{
		"its reasons": {
			held: &task.Held{
				Review:  &taskmodel.ReviewWait{Production: true},
				Reasons: []taskmodel.HeldReason{{Kind: taskmodel.HeldTask, Ref: "WORK-2"}, {Kind: taskmodel.HeldDeploy, Ref: "cccccccccc"}},
			},
			want: []string{`"text":"waits for WORK-2 and the deploy of cccccccc"`, `"back_to":"review"`, `"review_waits":"ok, waits for a production check"`},
		},
		"none it may see": {want: []string{`"text":"waits for something this token cannot see"`}},
		"the read fails":  {broken: true, want: []string{`"text":"waits for something this token cannot see"`}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.work.Status, r.work.HeldFrom = taskmodel.StatusHold, taskmodel.StatusReview
			r.work.HeldLog = []taskmodel.HeldChange{{At: at, By: "alice", Text: "a part"}, {At: at, By: "alice", Lifted: true, Text: "found one"}, {At: at, By: "system", Ended: true}}
			holds := taskmocks.NewHolds(t)
			r.cfg.Holds = holds
			var held map[bson.ObjectID]*task.Held
			if c.held != nil {
				held = map[bson.ObjectID]*task.Held{r.work.ID: c.held}
			}
			var err error
			if c.broken {
				err = errors.New("down")
			}
			holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(held, err).Once()
			r.comments.CommentService.EXPECT().ListByTask(mock.Anything, r.work.ID.Hex()).Return(nil, nil).Once()

			got := r.serve().must("get_task", map[string]any{"task_key": "WORK-1"})
			for _, w := range c.want {
				assert.Contains(t, got, w)
			}
			assert.Regexp(t, `"hold_log":\[\{"action":"ended".*"action":"lift".*"action":"hold"`, got)
		})
	}
}

// The available list has the held tasks after the ready ones, each with what it waits for.
func TestMCP_ListAvailableHasHeldTasksLast(t *testing.T) {
	r := newRig(t)
	r.project.Status = projectmodel.StatusActive
	held, ready := r.newTask("WORK-2", "measure"), r.newTask("WORK-3", "ready")
	held.Status, held.HeldFrom, held.Priority = taskmodel.StatusHold, taskmodel.StatusTodo, "critical"
	all := []*taskmodel.Task{held, ready}
	views, holds := mocks.NewViews(t), taskmocks.NewHolds(t)
	r.cfg.GTD, r.cfg.Holds = views, holds
	idx := gtd.NewIndex(all, []*projectmodel.Project{r.project}, utc.Now())
	views.EXPECT().ListView(mock.Anything, mock.Anything).Return(&gtd.Snapshot{Index: idx}, []*taskmodel.Task{ready}, nil).Once()
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(map[bson.ObjectID]*task.Held{
		held.ID: {Reasons: []taskmodel.HeldReason{{Kind: taskmodel.HeldOther, Text: "the new part"}}},
	}, nil).Once()

	got := r.serve().must("list_tasks", map[string]any{"view": "available"})
	assert.Regexp(t, `"key":"WORK-3".*"key":"WORK-2".*"text":"waits for the new part"`, got)
}

// A status filter means the stored status: a held task is in "hold", not where it was.
func TestMCP_ListByStatusHold(t *testing.T) {
	r := newRig(t)
	held, open := r.newTask("WORK-2", "held"), r.newTask("WORK-3", "open")
	held.Status, held.HeldFrom = taskmodel.StatusHold, taskmodel.StatusTodo
	r.tasks.Service.EXPECT().List(mock.Anything, mock.Anything).Return([]*taskmodel.Task{held, open}, nil)
	r.serve()

	got := r.must("list_tasks", map[string]any{"project_key": "WORK", "status": "hold"})
	assert.Contains(t, got, `"key":"WORK-2"`)
	assert.NotContains(t, got, `"key":"WORK-3"`)
	got = r.must("list_tasks", map[string]any{"project_key": "WORK", "status": "todo"})
	assert.NotContains(t, got, `"key":"WORK-2"`)
}
