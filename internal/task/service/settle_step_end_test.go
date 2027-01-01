package service

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// handoffs lies one level deeper than the task storage, so FindByID is that of the tasks.
type handoffs struct{ *mocks.HandoffStorage }

// settleStore is the task storage that also keeps hand-offs, as the one in Mongo does.
type settleStore struct {
	*mocks.Storage
	handoffs
}

// settled is a task whose session settles the text that reading sent back.
func settled() *model.Task {
	t := &model.Task{ID: bson.NewObjectID(), Title: "work task", Status: model.StatusTodo}
	t.Reading = &model.Reading{ID: bson.NewObjectID(), Hash: t.TextHash(), Outcome: model.ReadingBack}
	t.Assignment = &model.Assignment{ID: bson.NewObjectID(), Settle: &t.Reading.ID, ExpiresAt: utc.Now().Add(time.Hour)}
	return t
}

// Any change of the text ends the step, a title too; another write does not.
func TestEndSettling(t *testing.T) {
	for name, c := range map[string]struct {
		set  func(x *model.Task)
		ends bool
	}{
		"the same text":      {func(*model.Task) {}, false},
		"the description":    {func(x *model.Task) { x.Description = "settled" }, true},
		"the title":          {func(x *model.Task) { x.Title = "a clearer title" }, true},
		"a scenario":         {func(x *model.Task) { x.Scenarios = []model.Scenario{{ID: "S1", Text: "Scenario: it works"}} }, true},
		"no step, only work": {func(x *model.Task) { x.Description, x.Assignment.Settle = "settled", nil }, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := settled()
			c.set(x)
			store := settleStore{mocks.NewStorage(t), handoffs{mocks.NewHandoffStorage(t)}}
			if c.ends {
				store.HandoffStorage.EXPECT().ClearAssignment(t.Context(), x.ID, x.Assignment, model.EndTextSettled, mock.Anything).Return(false, errors.New("away")).Once()
			}
			(&TaskService{storage: store, log: zap.NewNop()}).notifyContentChanged(t.Context(), x)
		})
	}
}

// An edit of the title alone ends the step.
func TestUpdate_ATitleEndsTheSettling(t *testing.T) {
	x := settled()
	x.ProjectID, x.TenantID, x.Key = bson.NewObjectID(), "tenant-1", "DEMO-1"
	st, projects := settleStore{mocks.NewStorage(t), handoffs{mocks.NewHandoffStorage(t)}}, projectmocks.NewStorage(t)
	st.Storage.EXPECT().FindByID(mock.Anything, x.ID).Return(x, nil)
	st.Storage.EXPECT().Update(mock.Anything, mock.Anything).Return(nil).Once()
	projects.EXPECT().FindByID(mock.Anything, x.ProjectID).Return(&projectmodel.Project{ID: x.ProjectID}, nil).Maybe()
	st.HandoffStorage.EXPECT().ClearAssignment(mock.Anything, x.ID, x.Assignment, model.EndTextSettled, mock.Anything).Return(true, nil).Once()
	svc, _ := newTestService(t, st, projects)

	title := "a clearer title"
	_, err := svc.Update(testCtx(), x.ID.Hex(), &task.UpdateInput{Title: &title})
	require.NoError(t, err)
}

// No agent claims a task while a session settles its text; the refusal says what to do.
func TestWhyClaimed_TextBeingSettled(t *testing.T) {
	x := settled()
	store := mocks.NewStorage(t)
	store.EXPECT().FindByID(t.Context(), x.ID).Return(x, nil)
	s := &TaskService{storage: store}
	err := s.whyClaimed(t.Context(), x.ID, actor.Actor{ID: "tok", Type: actor.TypeAgent}, utc.Now())
	require.ErrorIs(t, err, task.ErrTextBeingSettled)
	require.ErrorContains(t, err, "do not claim it")
}
