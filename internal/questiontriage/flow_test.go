package questiontriage

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/questiontriage/mocks"
	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestFlow_TestableGoesBackAndDuplicateGetsTheLink(t *testing.T) {
	f := newFlow(t)
	rules := mocks.NewRules(t)
	rules.EXPECT().ProjectRules(mock.Anything, "u1", f.project).Return("Order questions are settled by running the matrix.", nil)
	f.tr.Rules = rules
	a, b := f.task("DEMO-1"), f.task("DEMO-2")

	f.llm.reply = `{"decision":"self","owner_only":false,"reason":"Run the comparison and pick the better order."}`
	q := f.ask(a, "Style first or scene first?")
	assert.True(t, q.Returned())
	assert.Equal(t, "Run the comparison and pick the better order.", q.Triage.Reason, "the reason is stored")
	assert.Equal(t, Model, q.Triage.Model)
	assert.Zero(t, f.inbox())
	assert.Contains(t, f.llm.prompts[0], "settled by running the matrix")
	require.Len(t, f.messages(), 1)
	assert.Contains(t, f.messages()[0], "Run the comparison and pick the better order.")
	assert.EqualValues(t, 350, f.budget.spent(), "3000 tokens in, 100 out; the rest of the reservation came back")

	f.llm.reply = `{"decision":"owner","owner_only":true,"reason":"A paid plan is the owner's."}`
	q = f.ask(a, "Move to the paid plan?")
	assert.True(t, q.WaitsForOwner())
	assert.Equal(t, 1, f.inbox())
	assert.Len(t, f.messages(), 1, "nothing is sent for a question that reached the owner")

	f.llm.reply = `{"decision":"duplicate","owner_only":true,"duplicate_of":"c1","reason":"The plan is asked already."}`
	q = f.ask(b, "Shall we pay for the bigger plan?")
	assert.True(t, q.Returned())
	assert.Equal(t, 1, f.inbox())
	require.Len(t, f.messages(), 2)
	assert.Contains(t, f.messages()[1], "The same question is open as DEMO-1 Q2")
}

func TestFlow_FailuresAndTheFullDayReachTheOwner(t *testing.T) {
	f := newFlow(t)
	tk := f.task("DEMO-1")
	rules := mocks.NewRules(t)
	rules.EXPECT().ProjectRules(mock.Anything, "u1", f.project).Return("", errors.New("github is down"))
	f.tr.Rules = rules

	f.llm.err = errors.New("overloaded")
	q := f.ask(tk, "a?")
	assert.True(t, q.WaitsForOwner())
	assert.Equal(t, "the sorting failed: model: overloaded", q.Triage.Reason)
	assert.Len(t, f.llm.prompts, 2, "tried twice")

	f.llm.err, f.llm.reply = nil, "no idea"
	assert.True(t, f.ask(tk, "b?").WaitsForOwner(), "an unusable answer")

	calls := len(f.llm.prompts)
	f.budget.limit = f.budget.spent() + 100
	q = f.ask(tk, "c?")
	assert.True(t, q.WaitsForOwner())
	assert.Equal(t, "the daily limit of the sorting is used up", q.Triage.Reason)
	assert.Len(t, f.llm.prompts, calls, "the model is not asked")
	assert.Equal(t, 3, f.inbox())
	assert.Empty(t, f.messages())
}

func TestFlow_InTriageBlocksDoneAndTheSweepFreesIt(t *testing.T) {
	f := newFlow(t)
	tk := f.task("DEMO-1")
	// Nothing starts, as with a hub that died right after storing.
	stuck := taskmocks.NewQuestionTriage(t)
	stuck.EXPECT().StartTriage(mock.Anything, tk.ID.Hex(), []string{"Q1"}).Return(nil).Once()
	f.tasks.SetQuestionTriage(stuck)
	assert.True(t, f.ask(tk, "a?").InTriage())
	assert.Zero(t, f.inbox())
	list, err := f.tasks.ListOpenQuestions(f.ctx)
	require.NoError(t, err)
	assert.Empty(t, list)
	f.book.rows[tk.ID].Status = taskmodel.StatusReview
	done := taskmodel.StatusDone
	_, err = f.tasks.Update(f.ctx, tk.ID.Hex(), &task.UpdateInput{Status: &done})
	require.ErrorContains(t, err, "Q1 is still being sorted")

	sw := &Sweeper{Tasks: f.tasks, Store: f.book.stale(), Log: zap.NewNop()}
	require.NoError(t, sw.Run(context.Background()))
	assert.Zero(t, f.inbox(), "a fresh one is left alone")
	f.book.rows[tk.ID].Questions[0].AskedAt = utc.Now().Add(-time.Hour)
	require.NoError(t, sw.Run(context.Background()))
	assert.Equal(t, 1, f.inbox())
}
