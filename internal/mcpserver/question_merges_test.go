package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	tasksvc "iamhero.dev/internal/task/service"
)

var _ task.MergeQuestions = (*tasksvc.TaskService)(nil)

type mergedNow struct {
	Deliveries
	state string
}

func (m mergedNow) Get(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
	return &deliverymodel.Delivery{PRs: []deliverymodel.PR{{Repo: "acme/app", Number: 12, State: m.state, MergeSHA: "abc"}}}, nil
}

type endsQuestions struct {
	task.Service
	ended []task.MergedPull
}

func (e *endsQuestions) EndMergeQuestions(_ context.Context, _ bson.ObjectID, merged []task.MergedPull) error {
	e.ended = append(e.ended, merged...)
	return nil
}

func (e *endsQuestions) WithdrawMergeQuestions(context.Context, bson.ObjectID, []string, string) error {
	return nil
}

func (e *endsQuestions) GetByKey(context.Context, string) (*taskmodel.Task, error) {
	return &taskmodel.Task{}, nil
}

// The merge came between the check of merge_pr and the write of the question.
func TestMergedMeanwhile(t *testing.T) {
	pull := taskmodel.PullRef{Repo: "acme/app", Number: 12}
	for state, want := range map[string][]task.MergedPull{
		deliverymodel.PRMerged: {{PullRef: pull, SHA: "abc"}}, deliverymodel.PROpen: nil,
	} {
		desk := &endsQuestions{}
		said := taskmocks.NewCommentService(t)
		said.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(nil, nil).Maybe()
		s := &Server{cfg: Config{Tasks: desk, Comments: said, Deliveries: mergedNow{state: state}, Logger: zap.NewNop()}}
		_, err := s.settleAsked(t.Context(), &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Status: taskmodel.StatusDone},
			[]*taskmodel.PullRef{nil, &pull}, []taskmodel.Question{{ID: "Q1"}, {ID: "Q2"}})
		require.NoError(t, err, state)
		assert.Equal(t, want, desk.ended, state)
	}
}
