package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var errNoAnswer = errors.New("the answer did not come")

// loss makes the first write that match picks and loses its answer: the
// request is over by then, as after a spent timeout.
type loss struct {
	match         func(*model.Task) bool
	before, after func()
	timeout       context.CancelFunc
	refused       bool          // the first write is not made at all
	wait          time.Duration // how long the first answer takes to get lost
	hit           bool
}

func (s *loss) lose(_ context.Context, t *model.Task, write func() error) error {
	if s.hit || !s.match(t) {
		return write()
	}
	s.hit = true
	if s.before != nil {
		s.before()
	}
	if !s.refused {
		if err := write(); err != nil {
			return err
		}
	}
	if s.after != nil {
		s.after()
	}
	time.Sleep(s.wait)
	s.timeout()
	return errNoAnswer
}

// closed counts the events that tell that the task is done.
func closed(t *testing.T, b *board, id bson.ObjectID) (n int) {
	t.Helper()
	for _, evt := range b.events {
		var x struct{ ID, Status string }
		if evt.EventType != "task.updated" {
			continue
		}
		require.NoError(t, json.Unmarshal(evt.Data, &x))
		if x.ID == id.Hex() && x.Status == model.StatusDone {
			n++
		}
	}
	return n
}

type tree struct{ top, parent, sub *model.Task }

func (b *board) status(ctx context.Context, svc task.Service, x *model.Task, to string) {
	b.t.Helper()
	_, err := svc.Update(ctx, x.ID.Hex(), &task.UpdateInput{Status: &to, Checkoff: true, CloseWithOpenSubtasks: true})
	require.NoError(b.t, err)
}

// child creates a task of the project, under parent when there is one.
func (b *board) child(ctx context.Context, svc task.Service, projectID string, parent *model.Task, title string) *model.Task {
	b.t.Helper()
	in := &task.CreateInput{ProjectID: projectID, Title: title}
	if parent != nil {
		in = &task.CreateInput{ParentTaskID: parent.ID.Hex(), Title: title}
	}
	made, err := svc.Create(ctx, in)
	require.NoError(b.t, err)
	return made
}

func (b *board) repeatsDaily(x *model.Task) {
	b.t.Helper()
	_, err := b.svc.Update(as(alice), x.ID.Hex(), &task.UpdateInput{Repeat: &model.RepeatRule{Every: 1, Unit: "day"}})
	require.NoError(b.t, err)
}

func is(x *model.Task) func(*model.Task) bool {
	return func(w *model.Task) bool { return w.ID == x.ID }
}

type lostCase struct {
	lose func(b *board, s *loss, tr tree)
	add  bool // a new subtask instead of closing the one there is
	open bool // the parent at the end
	subs int
}

// TestLostAnswer_WhatFollows: the database makes a write and its answer is lost.
// Everything that follows the write happens, and happens once.
func TestLostAnswer_WhatFollows(t *testing.T) {
	ctx := as(alice)
	reopen := func(b *board, tr tree) func() { return func() { b.status(ctx, b.svc, tr.sub, model.StatusTodo) } }
	for name, tc := range map[string]lostCase{
		"the parent's write": {
			lose: func(_ *board, s *loss, tr tree) { s.match = is(tr.parent) }, subs: 1,
		},
		"the parent's write, never made": {
			lose: func(_ *board, s *loss, tr tree) { s.match, s.refused = is(tr.parent), true }, subs: 1,
		},
		"the parent's write, the subtask was reopened before it": {
			lose: func(b *board, s *loss, tr tree) { s.match, s.before = is(tr.parent), reopen(b, tr) }, open: true, subs: 1,
		},
		"the parent's write, the subtask was reopened after it": {
			lose: func(b *board, s *loss, tr tree) { s.match, s.after = is(tr.parent), reopen(b, tr) }, open: true, subs: 1,
		},
		"the parent's write, the subtask was reopened, the answer is lost late": {
			lose: func(b *board, s *loss, tr tree) {
				s.match, s.before, s.wait = is(tr.parent), reopen(b, tr), 3100*time.Millisecond
			}, open: true, subs: 1,
		},
		"the parent's write, somebody saved the parent after it": {
			lose: func(b *board, s *loss, tr tree) {
				text := "from the agent"
				s.match = is(tr.parent)
				s.after = func() {
					_, err := b.svc.Update(ctx, tr.parent.ID.Hex(), &task.UpdateInput{Description: &text})
					require.NoError(b.t, err)
				}
			}, subs: 1,
		},
		"the write of a new occurrence": {
			lose: func(_ *board, s *loss, tr tree) {
				s.match = func(w *model.Task) bool { return w.ID != tr.parent.ID && w.Title == "parent" }
			}, subs: 1,
		},
		"the link to the new occurrence": {
			lose: func(_ *board, s *loss, tr tree) {
				s.match = func(w *model.Task) bool { return w.ID == tr.parent.ID && w.Repeat.NextID != nil }
			}, subs: 1,
		},
		"the subtask's write": {
			lose: func(_ *board, s *loss, tr tree) { s.match = is(tr.sub) }, subs: 1,
		},
		"a new subtask, the parent closed before it": {
			lose: func(b *board, s *loss, tr tree) {
				s.match = func(w *model.Task) bool { return w.Title == "one more" }
				s.before = func() { b.status(ctx, b.svc, tr.sub, model.StatusDone) }
			},
			add: true, open: true, subs: 2,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { runLost(t, tc) })
		})
	}
}

func runLost(t *testing.T, tc lostCase) {
	b, ctx := newBoard(t), as(alice)
	pid := b.project(alice).ID.Hex()
	tr := tree{top: b.child(ctx, b.svc, pid, nil, "top")}
	tr.parent = b.child(ctx, b.svc, pid, tr.top, "parent")
	tr.sub = b.child(ctx, b.svc, pid, tr.parent, "sub")
	b.repeatsDaily(tr.parent)

	request, timeout := context.WithCancel(ctx)
	defer timeout()
	s := &loss{timeout: timeout}
	tc.lose(b, s, tr)
	b.update, b.create = s.lose, s.lose
	svc := b.service()
	if tc.add {
		b.child(request, svc, pid, tr.parent, "one more")
	} else {
		b.status(request, svc, tr.sub, model.StatusDone)
	}
	require.True(t, s.hit, "no answer was lost")

	got := b.read(tr.parent.ID)
	require.Len(t, b.children(ctx, tr.parent.ID), tc.subs)
	if tc.open {
		require.Equal(t, model.StatusInProgress, got.Status)
		return
	}
	require.Equal(t, model.StatusDone, got.Status)
	closes := 0
	for _, c := range got.StatusHistory {
		if c.To == model.StatusDone {
			closes++
		}
	}
	require.Equal(t, 1, closes, "closed once")
	require.Equal(t, 1, closed(t, b, tr.parent.ID), "said once")
	require.NotNil(t, got.Repeat.NextID)
	siblings := b.children(ctx, tr.top.ID)
	require.Len(t, siblings, 2, "one next occurrence")
	require.Contains(t, []bson.ObjectID{siblings[0].ID, siblings[1].ID}, *got.Repeat.NextID)
}
