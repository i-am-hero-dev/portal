package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/zap"

	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestAskOwner_MergePRReportsEachOutcome(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	moot := func(id, answer string) taskmodel.Question {
		return taskmodel.Question{ID: id, Answer: answer, AnsweredWith: taskmodel.AnswerMoot, AnsweredAt: &at}
	}
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByKey(mock.Anything, "DEMO-1").Return(&taskmodel.Task{Questions: []taskmodel.Question{
		moot("Q1", "Withdrawn: it was pushed"), {ID: "Q2", Answer: "Yes", AnsweredAt: &at}, moot("Q3", "Pull request #3 of acme/app was merged."), {ID: "Q4"},
	}}, nil).Once()
	s := &Server{cfg: Config{Tasks: tasks, Logger: zap.NewNop()}}
	added := []taskmodel.Question{{ID: "Q1"}, {ID: "Q2"}, {ID: "Q3"}, {ID: "Q4"}}

	note := s.outcomes(context.Background(), &taskmodel.Task{Key: "DEMO-1"}, added, []string{"Q1"}, "it was pushed")
	assert.Equal(t, "withdrawn, the pull request changed while it was asked: Q1 (it was pushed). ended, the pull request is merged: Q3. "+
		"answered already, read it with get_task: Q2. Do not ask the others again. ", note)
	var pending []string
	for i := range added {
		if added[i].Open() {
			pending = append(pending, added[i].ID)
		}
	}
	assert.Equal(t, []string{"Q4"}, pending)
}
