package views

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func decidedTask() (*model.Task, time.Time) {
	now := time.Date(2026, 12, 1, 14, 0, 0, 0, time.UTC)
	t := &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-7", Status: model.StatusReview,
		Questions: []model.Question{
			{ID: "Q1", Text: "Color?", Answer: "Blue", AnsweredWith: model.AnswerOwn, AnsweredAt: &now, AskedBy: "alice"},
			{ID: "Q2", Text: "Color " + payload, Answer: "Green " + payload, AnsweredWith: model.AnswerOwn, AnsweredAt: &now, AskedBy: "alice", Replaces: "Q1"},
			{ID: "Q3", Text: "Color, once more?", Recommended: "Red", AskedBy: "alice", Replaces: "Q2"},
		}}
	for i := range 2 {
		w := t.WithDecisions(t.Questions[i:i+1], "u1", "you", now)
		t.Scenarios, t.ScenarioSeq = w.List, w.Seq
	}
	return t, now
}

func rendered(t *testing.T, c templ.Component) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, c.Render(context.Background(), &b))
	return b.String()
}

func TestDecided_TheScenarioPageOffersNoEdit(t *testing.T) {
	task, now := decidedTask()
	html := rendered(t, ScenarioPage(NewScenarioPageData(task, "S2", "spec", now)))
	require.Contains(t, html, "@decided")
	require.Contains(t, html, "your answer to Q2")
	require.Contains(t, html, "Remove scenario S2")
	require.NotContains(t, html, "Edit S2")
	require.NotContains(t, html, "Edit scenario S2")
	require.Contains(t, html, "· your answer to Q2, no edit ·")
	require.Contains(t, html, "Remove S2, your answer to Q2? Reports")
	require.NotContains(t, html, payload)
}

func TestDecided_TheQuestionsSayWhatReplacesWhat(t *testing.T) {
	task, _ := decidedTask()
	html := rendered(t, QuestionsPanel(NewQuestionsData(task)))
	require.Equal(t, 1, strings.Count(html, "No longer holds: Q2 decides it anew."))
	require.Contains(t, html, "replaces Q2:")
}
