package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmocks "iamhero.dev/internal/event/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
)

// An update of a task on hold changes its workflow status, not the hold: the task is
// stored on hold with the new status to go back to, and settled after the write.
func TestUpdate_ATaskOnHoldStaysThere(t *testing.T) {
	review, cancelled, todo, title, why := model.StatusReview, model.StatusCancelled, model.StatusTodo, "A new title", "not needed"
	inProgress := model.StatusInProgress
	for name, c := range map[string]struct {
		in           task.UpdateInput
		waits        bool
		status, from string
		begun        bool // the task was in progress when it was put on hold
	}{
		"taken, and it still waits":            {task.UpdateInput{Status: &inProgress}, true, model.StatusHold, model.StatusInProgress, false},
		"handed over":                          {task.UpdateInput{Status: &review}, true, model.StatusHold, model.StatusReview, true},
		"an edit":                              {task.UpdateInput{Title: &title}, true, model.StatusHold, model.StatusTodo, false},
		"the answer came while it was written": {task.UpdateInput{Title: &title}, false, model.StatusTodo, "", false},
		"put while its answer came":            {task.UpdateInput{Hold: &task.HoldInput{Text: "the answer"}}, false, model.StatusTodo, "", false},
		"opened again, it still waits":         {task.UpdateInput{Status: &todo}, true, model.StatusHold, model.StatusTodo, false},
		"closed":                               {task.UpdateInput{Status: &cancelled, Reason: &why}, true, model.StatusCancelled, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			tk := &model.Task{
				ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), TenantID: "tenant-1", Key: "DEMO-1",
				Title: "old", Status: model.StatusHold, HeldFrom: model.StatusTodo, HeldBy: &model.HeldReason{Kind: model.HeldOther, Text: "a part"},
			}
			if c.in.Status == &todo {
				tk.Status, tk.HeldFrom = model.StatusCancelled, ""
			}
			if c.begun {
				tk.HeldFrom = model.StatusInProgress
			}
			st, projects, holds, pub := mocks.NewStorage(t), projectmocks.NewStorage(t), mocks.NewHolds(t), eventmocks.NewPublisher(t)
			var writes [][2]string
			st.EXPECT().FindByID(mock.Anything, tk.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*model.Task, error) { cp := *tk; return &cp, nil })
			st.EXPECT().Update(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *model.Task) error {
				*tk = *in
				writes = append(writes, [2]string{in.Status, in.HeldFrom})
				return nil
			})
			projects.EXPECT().FindByID(mock.Anything, tk.ProjectID).Return(&projectmodel.Project{ID: tk.ProjectID}, nil).Maybe()
			held := map[bson.ObjectID]*task.Held{}
			if c.waits {
				held[tk.ID] = &task.Held{Reasons: []model.HeldReason{*tk.HeldBy}}
			}
			holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(held, nil)
			pub.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil)
			svc, _ := newTestService(t, st, projects)
			svc.publisher, svc.holds = pub, holds

			_, err := svc.Update(testCtx(), tk.ID.Hex(), &c.in)
			require.NoError(t, err)
			assert.Equal(t, [2]string{c.status, c.from}, [2]string{tk.Status, tk.HeldFrom})
			if c.waits && c.status == model.StatusHold && c.in.Status != &todo { // a reopened task is held by the settling after the write
				assert.Equal(t, [2]string{c.status, c.from}, writes[0], "the write itself keeps the hold")
			}
			if c.status == model.StatusCancelled {
				assert.Nil(t, tk.HeldBy, "a closed task drops the hold put by hand")
			}
		})
	}
}
