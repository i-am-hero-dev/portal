package mcpserver

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmocks "iamhero.dev/internal/project/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// statusIs matches an UpdateInput that sets exactly this status.
func statusIs(st string) any {
	return mock.MatchedBy(func(in *task.UpdateInput) bool { return in.Status != nil && *in.Status == st })
}

// HERO-70: ready_for_review walks todo → in_progress → review through Update.
func TestMoveToReview_WalksTheWorkflow(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Status: "todo"}
	tasks := taskmocks.NewService(t)
	projects := projectmocks.NewService(t)
	projects.EXPECT().GetByID(mock.Anything, tk.ProjectID.Hex()).Return(nil, errors.New("gone")) // → default workflow
	tasks.EXPECT().Update(mock.Anything, tk.ID.Hex(), statusIs("in_progress")).Return(tk, nil).Once()
	tasks.EXPECT().Update(mock.Anything, tk.ID.Hex(), statusIs("review")).Return(tk, nil).Once()
	s := &Server{cfg: Config{Tasks: tasks, Projects: projects}}

	st, note := s.moveToReview(context.Background(), tk, false)
	assert.Equal(t, "review", st)
	assert.Equal(t, "moved todo → in_progress → review", note)
}

// A refused step (e.g. open dependencies) stops the walk and says why.
func TestMoveToReview_StopsOnRefusal(t *testing.T) {
	tk := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Status: "todo"}
	tasks := taskmocks.NewService(t)
	projects := projectmocks.NewService(t)
	projects.EXPECT().GetByID(mock.Anything, mock.Anything).Return(nil, errors.New("gone"))
	tasks.EXPECT().Update(mock.Anything, mock.Anything, statusIs("in_progress")).Return(nil, errors.New("blocked")).Once()
	s := &Server{cfg: Config{Tasks: tasks, Projects: projects}}

	st, note := s.moveToReview(context.Background(), tk, false)
	assert.Equal(t, "todo", st)
	assert.Contains(t, note, "moving to in_progress failed: blocked")
}

// Review, done and cancelled tasks are left alone, with no calls at all.
func TestMoveToReview_LeavesHandedOverTasks(t *testing.T) {
	s := &Server{cfg: Config{Tasks: taskmocks.NewService(t), Projects: projectmocks.NewService(t)}}
	for _, st := range []string{"review", "done", "cancelled"} {
		got, note := s.moveToReview(context.Background(), &taskmodel.Task{Status: st}, false)
		assert.Equal(t, st, got)
		assert.Empty(t, note)
	}
}
