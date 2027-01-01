package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmocks "iamhero.dev/internal/event/mocks"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A step to settle a text is assigned only for the back about the text that the task has,
// and not to the session that gave it back since the text was last asked about.
func TestAssign_SettleStep(t *testing.T) {
	answered := utc.Now().Add(-time.Hour)
	for name, c := range map[string]struct {
		set    func(x *model.Task)
		writes bool
		want   error
	}{
		"the text changed":      {func(x *model.Task) { x.Description = "changed by the owner" }, false, task.ErrHandoffChanged},
		"ready meanwhile":       {func(x *model.Task) { x.Reading.Outcome = model.ReadingReady }, false, task.ErrHandoffChanged},
		"given back before":     {func(x *model.Task) { x.Refusals = []model.Refusal{{SessionID: "s-codex", At: utc.Now()}} }, true, task.ErrSettleRefused},
		"given back by another": {func(x *model.Task) { x.Refusals = []model.Refusal{{SessionID: "s-other", At: utc.Now()}} }, true, task.ErrHandoffChanged},
		"in the same moment as the answer": {func(x *model.Task) {
			x.Questions = []model.Question{{ID: "Q1", AnsweredAt: &answered}}
			x.Reading.AnsweredAt = nil
			x.Refusals = []model.Refusal{{SessionID: "s-codex", At: answered}}
		}, true, task.ErrSettleRefused},
		"answered after it gave the step back": {func(x *model.Task) {
			x.Questions = []model.Question{{ID: "Q1", AnsweredAt: &answered}}
			x.Refusals = []model.Refusal{{SessionID: "s-codex", At: answered.Add(-time.Minute)}}
		}, true, task.ErrHandoffChanged},
		"another back since": {func(x *model.Task) {
			x.Reading.AnsweredAt = &answered
			x.Refusals = []model.Refusal{{SessionID: "s-codex", At: answered.Add(-time.Minute)}}
		}, true, task.ErrHandoffChanged},
	} {
		t.Run(name, func(t *testing.T) {
			x := &model.Task{ID: bson.NewObjectID(), Key: "WORK-1", Title: "work task", Status: model.StatusTodo}
			x.Reading = &model.Reading{ID: bson.NewObjectID(), Hash: x.TextHash(), Outcome: model.ReadingBack}
			settle := x.Reading.ID
			c.set(x)
			store := mocks.NewHandoffStorage(t)
			store.EXPECT().FindByID(mock.Anything, x.ID).Return(x, nil)
			if c.writes {
				store.EXPECT().SetAssignment(mock.Anything, x, mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Once()
			}
			s := service.NewHandoffService(store, nil, eventmocks.NewPublisher(t), nil, zap.NewNop())
			_, err := s.Assign(tenant.Set(t.Context(), "u1"), x.ID.Hex(), task.AssignInput{SessionID: "s-codex", Settle: &settle})
			require.ErrorIs(t, err, c.want)
			assert.Nil(t, x.Assignment)
		})
	}
}
