package view

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"

	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// oneTask is the task service over one task with no subtasks.
func oneTask(t *testing.T, tk *model.Task) *mocks.Service {
	t.Helper()
	svc := mocks.NewService(t)
	svc.EXPECT().GetByID(mock.Anything, tk.ID.Hex()).Return(tk, nil).Maybe()
	svc.EXPECT().ListSubtasks(mock.Anything, tk.ID.Hex()).Return(nil, nil).Maybe()
	return svc
}

// noComments is the comment service of a task without comments.
func noComments(t *testing.T, tk *model.Task) *mocks.CommentService {
	t.Helper()
	svc := mocks.NewCommentService(t)
	svc.EXPECT().ListByTask(mock.Anything, tk.ID.Hex()).Return(nil, nil).Maybe()
	return svc
}

// seenBadges is the badges mock and what it was asked: the open tabs and whether to mark them seen.
type seenBadges struct {
	mock   *viewmocks.TabBadges
	active []string
	marks  []bool
}

func newSeenBadges(t *testing.T, tk *model.Task) *seenBadges {
	t.Helper()
	b := &seenBadges{mock: viewmocks.NewTabBadges(t)}
	b.mock.EXPECT().Badges(mock.Anything, tk.ID.Hex(), tk.Key, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _, _, active string, mark bool) (map[string]int, error) {
			b.active = append(b.active, active)
			b.marks = append(b.marks, mark)
			return map[string]int{"room": 2}, nil
		}).Maybe()
	return b
}
