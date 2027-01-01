package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// TestAutoComplete_SubtaskOpenAgain: a subtask is reopened, added or moved in
// after the open subtasks were counted and before the parent is closed, or a new
// one is stored right after that. The parent is open at the end, so is the done
// one above it. A repeating one is not scheduled when the subtask came first.
func TestAutoComplete_SubtaskOpenAgain(t *testing.T) {
	ctx := as(alice)
	type run func(b *board, pid string, parent, sub *model.Task)
	// between closes sub, and act happens after the count.
	between := func(act run) run {
		return func(b *board, pid string, parent, sub *model.Task) {
			came := false
			b.update = func(_ context.Context, w *model.Task, write func() error) error {
				if !came && w.ID == parent.ID {
					came = true
					act(b, pid, parent, sub)
				}
				return write()
			}
			b.status(ctx, b.service(), sub, model.StatusDone)
			require.True(b.t, came, "nothing came between")
			require.Nil(b.t, b.read(parent.ID).Repeat.NextID)
		}
	}
	for name, act := range map[string]run{
		"reopened": between(func(b *board, _ string, _, sub *model.Task) { b.status(ctx, b.svc, sub, model.StatusTodo) }),
		"added":    between(func(b *board, pid string, parent, _ *model.Task) { b.child(ctx, b.svc, pid, parent, "one more") }),
		"moved in": between(func(b *board, pid string, parent, _ *model.Task) {
			x, to := b.child(ctx, b.svc, pid, nil, "moved"), parent.ID.Hex()
			_, err := b.svc.Update(ctx, x.ID.Hex(), &task.UpdateInput{ParentTaskID: &to})
			require.NoError(b.t, err)
		}),
		"stored after the parent closed": func(b *board, pid string, parent, sub *model.Task) {
			came := false
			b.create = func(_ context.Context, _ *model.Task, write func() error) error {
				if !came {
					came = true
					b.status(ctx, b.svc, sub, model.StatusDone)
					require.Equal(b.t, model.StatusDone, b.read(parent.ID).Status)
				}
				return write()
			}
			b.child(ctx, b.service(), pid, parent, "one more")
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBoard(t)
			pid := b.project(alice).ID.Hex()
			top := b.child(ctx, b.svc, pid, nil, "top")
			parent := b.child(ctx, b.svc, pid, top, "parent")
			sub := b.child(ctx, b.svc, pid, parent, "sub")
			b.repeatsDaily(parent)
			b.status(ctx, b.svc, top, model.StatusDone) // by hand, over an open subtask
			require.Equal(t, model.StatusDone, b.read(top.ID).Status)

			act(b, pid, parent, sub)
			for _, x := range []*model.Task{parent, top} {
				got := b.read(x.ID)
				require.Equal(t, model.StatusInProgress, got.Status, got.Title)
				require.Nil(t, got.CompletedAt)
			}
		})
	}
	t.Run("a parent done before stays done", func(t *testing.T) {
		b := newBoard(t)
		pid := b.project(alice).ID.Hex()
		parent := b.child(ctx, b.svc, pid, nil, "parent")
		b.status(ctx, b.svc, parent, model.StatusDone)
		b.child(ctx, b.svc, pid, parent, "one more")
		require.Equal(t, model.StatusDone, b.read(parent.ID).Status)
	})
}

// The database fails after the write that the reopen got ahead of: the next
// counts of subtasks, and the next writes.
func TestAutoComplete_FailuresAfterTheReopen(t *testing.T) {
	ctx := as(alice)
	for name, tc := range map[string]struct {
		counts, writes int
		reopened       bool // the subtask, before the parent is closed
		done           bool // the parent at the end
	}{
		"one count fails":                     {counts: 1, reopened: true},
		"no count works":                      {counts: 3, reopened: true},
		"one write fails":                     {writes: 1, reopened: true},
		"one count fails, nothing reopened":   {counts: 1, done: true},
		"nobody can tell that it is finished": {counts: 3},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBoard(t)
			pid := b.project(alice).ID.Hex()
			parent := b.child(ctx, b.svc, pid, nil, "parent")
			sub := b.child(ctx, b.svc, pid, parent, "sub")
			b.repeatsDaily(parent)
			came := false
			b.count = func() error {
				if came && tc.counts > 0 {
					tc.counts--
					return errors.New("connection reset")
				}
				return nil
			}
			b.update = func(_ context.Context, w *model.Task, write func() error) error {
				switch {
				case !came && w.ID == parent.ID:
					came = true
					if tc.reopened {
						b.status(ctx, b.svc, sub, model.StatusTodo)
					}
				case came && tc.writes > 0:
					tc.writes--
					return errors.New("connection reset")
				}
				return write()
			}
			b.status(ctx, b.service(), sub, model.StatusDone)
			require.Zero(t, tc.counts+tc.writes, "not every failure came")
			got := b.read(parent.ID)
			require.Equal(t, tc.done, got.Status == model.StatusDone, got.Status)
			require.Equal(t, tc.done, got.Repeat.NextID != nil, "the next occurrence")
		})
	}
}
