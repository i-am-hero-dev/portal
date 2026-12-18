package views

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/task/model"
)

// A question the system closed as moot is not shown as the owner's decision.
func TestDecisionMeta_MootIsClosedBySystem(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	q := &model.Question{AskedBy: "system", AnsweredWith: model.AnswerMoot, AnsweredAt: &at}
	got := decisionMeta(q)
	require.Contains(t, got, "closed by the system")
	require.NotContains(t, got, "owner")
}

// A moot question is shown dim under the decisions and is not counted as one.
func TestQuestionsPanel_MootIsNotADecision(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	tk := &model.Task{Questions: []model.Question{
		{ID: "Q1", Text: "Port?", Answer: "8080", AnsweredWith: model.AnswerOwn, AnsweredAt: &at, AskedBy: "a"},
		{ID: "Q2", Text: "Split it?", Answer: "Moot: x", AnsweredWith: model.AnswerMoot, AnsweredAt: &at, AskedBy: "system"},
	}}
	d := NewQuestionsData(tk)
	require.Len(t, d.Answered, 1)
	require.Len(t, d.Moot, 1)
	var sb strings.Builder
	require.NoError(t, QuestionsPanel(d).Render(context.Background(), &sb))
	out := sb.String()
	require.Contains(t, out, "Split it?")
	require.Contains(t, out, "closed by the system")
	require.NotContains(t, out, "Moot: x", "the system's note is not shown as an answer")
	require.NotContains(t, out, "asked by system")
}

// With an open owner question the Done… choice submits at once, so the
// refusal shows before any reason is typed; without one it asks for the reason.
func TestStatusEdit_DoneAsksForNoReasonWhenAQuestionBlocks(t *testing.T) {
	render := func(blocking int) string {
		var sb strings.Builder
		require.NoError(t, TaskStatusEdit(TaskItem{ID: "1", Status: "in_progress", BlockingQuestions: blocking}, []string{"review"}).Render(context.Background(), &sb))
		return sb.String()
	}
	require.Contains(t, render(0), "why done without review?")
	require.NotContains(t, render(1), "why done without review?")
}

// A task whose only question was closed as moot still shows that record.
func TestQuestionsPanel_OnlyMootStillShows(t *testing.T) {
	at := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	d := NewQuestionsData(&model.Task{Questions: []model.Question{
		{ID: "Q1", Text: "Split it?", AnsweredWith: model.AnswerMoot, AnsweredAt: &at, AskedBy: "system"},
	}})
	require.False(t, d.Empty())
	var sb strings.Builder
	require.NoError(t, QuestionsPanel(d).Render(context.Background(), &sb))
	require.Contains(t, sb.String(), "Split it?")
}
