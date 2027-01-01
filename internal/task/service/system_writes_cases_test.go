package service_test

import (
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

type systemWrite func(w *writer) (check func(*model.Task))

func systemWrites() map[string]systemWrite {
	return map[string]systemWrite{
		"auto-complete": func(w *writer) func(*model.Task) {
			parent := w.new(nil, "parent")
			sub := w.new(parent, "sub")
			svc := w.watched()
			w.match = is(parent)
			w.status(as(alice), svc, sub, model.StatusDone)
			return func(got *model.Task) {
				require.Equal(w.t, model.StatusDone, got.Status)
				require.NotNil(w.t, got.CompletedAt)
				n := len(got.StatusHistory)
				require.Equal(w.t, "auto-complete", got.StatusHistory[n-1].Reason)
				require.NotEqual(w.t, model.StatusDone, got.StatusHistory[n-1].From, "written once")
			}
		},
		"auto-revert": func(w *writer) func(*model.Task) {
			parent := w.new(nil, "parent")
			sub := w.new(parent, "sub")
			w.set(sub, done())
			svc := w.watched()
			w.match = is(parent)
			w.status(as(alice), svc, sub, model.StatusTodo)
			return func(got *model.Task) {
				require.Equal(w.t, model.StatusInProgress, got.Status)
				require.Nil(w.t, got.CompletedAt)
			}
		},
		"repeat, the finished task": func(w *writer) func(*model.Task) {
			x := w.new(nil, "daily")
			w.set(x, daily())
			svc := w.watched()
			w.match = func(y *model.Task) bool { return y.ID == x.ID && y.Repeat.NextID != nil }
			w.status(as(alice), svc, x, model.StatusDone)
			return func(got *model.Task) {
				require.NotNil(w.t, got.Repeat.NextID)
				require.Equal(w.t, "daily", w.read(*got.Repeat.NextID).Title)
			}
		},
		"repeat, the next task": func(w *writer) func(*model.Task) {
			x := w.new(nil, "daily")
			w.set(x, daily())
			theirs := w.new(nil, "theirs")
			svc := w.watched()
			w.match = func(y *model.Task) bool { return y.ID != x.ID && y.Repeat != nil }
			w.also = func() { w.set(w.read(w.hit), &task.UpdateInput{DependsOn: []string{theirs.ID.Hex()}}) }
			w.status(as(alice), svc, x, model.StatusDone)
			return func(got *model.Task) {
				require.Equal(w.t, daily().Repeat.Unit, got.Repeat.Rule.Unit)
				require.Equal(w.t, got.ID, *w.read(x.ID).Repeat.NextID)
				require.Equal(w.t, []bson.ObjectID{theirs.ID}, got.DependsOn)
			}
		},
		"repeat, the next task got its own rule": func(w *writer) func(*model.Task) {
			x := w.new(nil, "daily")
			w.set(x, daily())
			svc := w.watched()
			w.match = func(y *model.Task) bool { return y.ID != x.ID && y.Repeat != nil }
			w.also = func() {
				w.set(w.read(w.hit), &task.UpdateInput{Repeat: &model.RepeatRule{Every: 2, Unit: "week"}})
			}
			w.status(as(alice), svc, x, model.StatusDone)
			return func(got *model.Task) {
				require.Equal(w.t, "week", got.Repeat.Rule.Unit)
				require.Equal(w.t, got.ID, *w.read(x.ID).Repeat.NextID)
			}
		},
		"reorder, the moved task": func(w *writer) func(*model.Task) {
			parent := w.new(nil, "parent")
			a, b := w.new(parent, "a"), w.new(parent, "b")
			svc := w.watched()
			w.match = is(a)
			require.NoError(w.t, svc.ReorderSubtask(as(alice), a.ID.Hex(), 1))
			return func(got *model.Task) {
				require.Equal(w.t, []int{1, 0}, []int{got.DependencyOrder, w.read(b.ID).DependencyOrder})
			}
		},
		"reorder, a sibling": func(w *writer) func(*model.Task) {
			parent := w.new(nil, "parent")
			a, b := w.new(parent, "a"), w.new(parent, "b")
			svc := w.watched()
			w.match = is(b)
			require.NoError(w.t, svc.ReorderSubtask(as(alice), a.ID.Hex(), 1))
			return func(got *model.Task) {
				require.Equal(w.t, []int{0, 1}, []int{got.DependencyOrder, w.read(a.ID).DependencyOrder})
			}
		},
		"a blocker moved away": func(w *writer) func(*model.Task) {
			parent := w.new(nil, "parent")
			a, b := w.new(parent, "a"), w.new(parent, "b")
			w.set(b, &task.UpdateInput{BlockedBy: []string{a.ID.Hex()}})
			svc := w.watched()
			w.match = is(b)
			top := ""
			_, err := svc.Update(as(alice), a.ID.Hex(), &task.UpdateInput{ParentTaskID: &top})
			require.NoError(w.t, err)
			return func(got *model.Task) { require.Empty(w.t, got.BlockedBy) }
		},
	}
}
