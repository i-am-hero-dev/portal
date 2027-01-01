package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	servicemocks "iamhero.dev/internal/task/service/mocks"
)

// watchFunc is a watcher of the status changes of the epic.
type watchFunc func(task.Change)

func (f watchFunc) TaskChanged(_ context.Context, c task.Change) { f(c) }

// publishFunc sees every event before the rig keeps it.
type publishFunc func(*eventmodel.Event)

func (f publishFunc) Publish(_ context.Context, e *eventmodel.Event) error { f(e); return nil }
func (f publishFunc) Close() error                                         { return nil }

// supersede is what can overtake a close of the epic.
var supersede = map[string]func(*epicRig){
	"reopened": func(r *epicRig) {
		r.change(r.epic, func(t *taskmodel.Task) {
			t.Status = taskmodel.StatusInProgress
			t.StatusHistory = append(t.StatusHistory, taskmodel.StatusChange{To: t.Status})
		})
	},
	"reopened and closed again": func(r *epicRig) {
		r.change(r.epic, func(t *taskmodel.Task) {
			t.StatusHistory = append(t.StatusHistory, taskmodel.StatusChange{To: "in_progress"}, taskmodel.StatusChange{To: "done"})
		})
	},
	"deleted": func(r *epicRig) { delete(r.tasks, r.epic) },
}

// watched records what followed from closes of the epic, in order; updates counts the
// announcements of the task, which are not an effect of the close.
type watched struct {
	log     []string
	updates int
}

// watchEpic gives the epic a parent, a repeat rule and a split offer, so that a close has
// every effect. during runs inside each effect.
func watchEpic(t *testing.T, r *epicRig, during func(effect string)) *watched {
	got := &watched{}
	seen := func(effect string) {
		got.log = append(got.log, effect)
		during(effect)
	}
	r.change(r.epic, func(tk *taskmodel.Task) {
		tk.ParentTaskID, tk.Title = &r.parent, "Epic"
		tk.Repeat = &taskmodel.RepeatState{Rule: taskmodel.RepeatRule{Every: 1, Unit: "day"}}
		tk.Questions = []taskmodel.Question{{ID: "Q1", Text: "Split it?", Ref: taskmodel.SplitRefPrefix + "one"}}
	})
	store := r.svc.storage.(*taskmocks.Storage)
	store.EXPECT().NextNumber(mock.Anything, mock.Anything).Return(int64(9), nil).Maybe()
	store.EXPECT().Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, tk *taskmodel.Task) error {
		seen("repeat")
		tk.ID = bson.NewObjectID()
		return nil
	}).Maybe()
	questions := servicemocks.NewQuestionStore(t)
	questions.EXPECT().CloseSplitOffer(mock.Anything, r.epic, "Q1", mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, bson.ObjectID, string, string, time.Time) error { seen("questions"); return nil }).Maybe()
	r.svc.storage = struct {
		*taskmocks.Storage
		*servicemocks.QuestionStore
	}{store, questions}
	r.svc.stopHosted = func(_ context.Context, id bson.ObjectID) error {
		if id == r.epic {
			seen("stop")
		}
		return nil
	}
	r.svc.watcher = watchFunc(func(c task.Change) {
		if c.TaskID == r.epic && c.Kind == task.ChangeStatus {
			seen("notice")
		}
	})
	r.svc.publisher = publishFunc(func(e *eventmodel.Event) {
		if !strings.Contains(string(e.Data), `"`+r.epic.Hex()+`"`) {
			return
		}
		switch e.EventType {
		case "task.completed":
			seen("completed")
		case "task.updated":
			got.updates++
		}
	})
	return got
}
