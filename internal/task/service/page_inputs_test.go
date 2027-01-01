package service_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/errx"
)

const refURL = "https://github.com/acme/app/issues/7"

// seeded is a subtask with a sibling, under a parent, of one user.
type seeded struct {
	pid                string
	parent, x, sibling *model.Task
}

func (b *board) seed(user string) seeded {
	ctx, pid := as(user), b.project(user).ID.Hex()
	s := seeded{pid: pid, parent: b.child(ctx, b.svc, pid, nil, "Parent")}
	s.x = b.child(ctx, b.svc, pid, s.parent, "The task")
	s.sibling = b.child(ctx, b.svc, pid, s.parent, "Its sibling")
	row := b.row(ctx, s.x.ID)
	row.References = []model.Reference{{URL: refURL}}
	b.put(row)
	return s
}

// Bad input of the task page is refused with an error the form can show, and
// nothing is written.
func TestPageInput_IsRefusedAndWritesNothing(t *testing.T) {
	b := newBoard(t)
	s, ctx := b.seed(alice), as(alice)
	id := s.x.ID.Hex()
	comments := mocks.NewCommentStorage(t) // no call of it is expected
	notes, err := service.NewCommentService(service.CommentConfig{Storage: comments, TaskStorage: b.store, Publisher: b.publisher(), Logger: zap.NewNop()})
	require.NoError(t, err)
	mover, err := service.NewMoveService(b.svc, notes, zap.NewNop())
	require.NoError(t, err)

	update := func(taskID string, in task.UpdateInput) error {
		_, err := b.svc.Update(ctx, taskID, &in)
		return err
	}
	create := func(in task.CreateInput) error {
		_, err := b.svc.Create(ctx, &in)
		return err
	}
	str := func(v string) *string { return &v }
	long := strings.Repeat("x", 100_000)
	cases := map[string]func() error{
		"no title":          func() error { return create(task.CreateInput{ProjectID: s.pid}) },
		"date that is none": func() error { return create(task.CreateInput{ProjectID: s.pid, Title: "New", DueAt: "tomorrow-ish"}) },
		"empty title":       func() error { return update(id, task.UpdateInput{Title: str("  ")}) },
		"long title":        func() error { return update(id, task.UpdateInput{Title: &long}) },
		"unknown type":      func() error { return update(id, task.UpdateInput{Type: str("banana")}) },
		"unknown priority":  func() error { return update(id, task.UpdateInput{Priority: str("banana")}) },
		"unknown status":    func() error { return update(id, task.UpdateInput{Status: str("banana")}) },
		"source with script": func() error {
			return update(id, task.UpdateInput{Source: &model.Source{Title: "A call", URL: "javascript:alert(1)"}})
		},
		"subtask without a title": func() error {
			return create(task.CreateInput{ParentTaskID: id})
		},
		"order past the end": func() error { return b.svc.ReorderSubtask(ctx, id, 2) },
		"closing without a reason": func() error {
			return update(id, task.UpdateInput{Status: str(model.StatusDone), Reason: str(" "), CloseDirect: true})
		},
		"empty comment": func() error {
			_, err := notes.Create(ctx, id, " ")
			return err
		},
		"reference that is no link": func() error {
			_, err := b.svc.AddReference(ctx, id, "javascript:alert(1)", "")
			return err
		},
		"the same reference twice": func() error {
			_, err := b.svc.AddReference(ctx, id, refURL, "issue")
			return err
		},
		"parent that is the task": func() error {
			_, err := mover.SetParent(ctx, id, id)
			return err
		},
		"parent that is no id": func() error {
			_, err := mover.SetParent(ctx, id, "banana")
			return err
		},
		"task id that is none": func() error { return update("banana", task.UpdateInput{Title: str("New")}) },
		"task that is gone":    func() error { return update(bson.NewObjectID().Hex(), task.UpdateInput{Title: str("New")}) },
	}
	before := maps.Clone(b.rows)
	for name, run := range cases {
		err := run()
		require.Error(t, err, name)
		code := errx.HTTPStatus(err)
		assert.True(t, code >= 400 && code < 500, "%s: %d %v", name, code, err)
		assert.Equal(t, before, b.rows, name)
	}
}

// The owner cannot tie a task of theirs to a task or project of another tenant,
// and somebody else's ids open nothing.
func TestPageInput_NamesAnotherTenant(t *testing.T) {
	b := newBoard(t)
	theirs, mine := b.seed(alice), b.seed(bob)
	ctx, id := as(bob), mine.x.ID.Hex()
	mover, err := service.NewMoveService(b.svc, mocks.NewCommentService(t), zap.NewNop())
	require.NoError(t, err)
	before := maps.Clone(b.rows)

	_, err = b.svc.Create(ctx, &task.CreateInput{ProjectID: theirs.pid, Title: "New task"})
	assert.Equal(t, 404, errx.HTTPStatus(err), "their project: %v", err)
	_, err = mover.SetParent(ctx, id, theirs.x.ID.Hex())
	assert.Equal(t, 404, errx.HTTPStatus(err), "their parent: %v", err)
	title := "Mine now"
	_, err = b.svc.Update(ctx, theirs.x.ID.Hex(), &task.UpdateInput{Title: &title})
	assert.Equal(t, 404, errx.HTTPStatus(err), "their task: %v", err)
	assert.Equal(t, 404, errx.HTTPStatus(b.svc.Delete(ctx, theirs.x.ID.Hex())))
	assert.Equal(t, before, b.rows)
}
