package views

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestQuestionsPanel_OpenAndAnswered(t *testing.T) {
	at := time.Now()
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: "Repo or vault?", Why: "public mirror", Recommended: "private repo", AskedBy: "Claude"},
		{ID: "Q2", Text: "Caps?", Answer: "2 and 15", AnsweredWith: model.AnswerOwn, AnsweredAt: &at},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.Contains(t, out, "1 open")
	assert.Contains(t, out, "<h2 id=\"decisions-h\">Decisions</h2>")
	assert.Contains(t, out, `/questions/Q1/answer`)
	assert.Contains(t, out, `name="accept" value="1"`)
	assert.Contains(t, out, "ACCEPT")
	assert.Equal(t, 1, strings.Count(out, "<textarea"), "only the open question has a field")
	assert.Contains(t, out, "2 and 15")
	assert.Contains(t, out, "owner answered")
}

// A decision recorded from the chat says so and names who recorded it.
func TestQuestionsPanel_ChatAnswer(t *testing.T) {
	at := time.Now()
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: "Gap between posts?", Answer: "120 min", AnsweredWith: model.AnswerChat, AnsweredAt: &at, AskedBy: "Claude <b>x</b>"},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.NotContains(t, out, "<h2 id=\"questions-h\">", "nothing is open: no Questions header")
	assert.Contains(t, out, "owner, in chat · recorded by Claude &lt;b&gt;x&lt;/b&gt;")
}

func TestQuestionsPanel_EmptyIsAnAnchor(t *testing.T) {
	out := renderSource(t, QuestionsPanel(NewQuestionsData(&model.Task{ID: bson.NewObjectID()})))
	assert.Contains(t, out, `id="task-questions"`)
	assert.NotContains(t, out, "<section")
}

func TestQuestionsPanel_AgentTextEscaped(t *testing.T) {
	p := `<img src=x onerror=alert(1)><script>x</script>`
	at := time.Now()
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: p, Why: p, Recommended: p, AskedBy: p},
		{ID: "Q2", Text: p, Answer: p, AnsweredAt: &at},
	}}
	for _, out := range []string{
		renderSource(t, QuestionsPanel(NewQuestionsData(tk))),
	} {
		assert.NotContains(t, out, "<img src=x")
		assert.NotContains(t, out, "<script>")
	}
}

// A decision shows question, recommendation, answer, who and when.
func TestQuestionsPanel_DecisionRecord(t *testing.T) {
	at := time.Date(2026, 12, 16, 12, 25, 0, 0, time.UTC)
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: "Repo or vault?", Why: "public mirror", Recommended: "private repo", AskedBy: "claude", Answer: "private repo", AnsweredWith: model.AnswerRecommended, AnsweredAt: &at},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.Contains(t, out, "Repo or vault?")
	assert.Contains(t, out, "why: public mirror")
	assert.Contains(t, out, "Answer:")
	assert.Contains(t, out, "owner accepted the recommendation · asked by claude · 2026-12-16 12:25 UTC")
	assert.NotContains(t, out, "Recommended:", "an accepted recommendation is the answer; not shown twice")
	assert.Contains(t, out, `id="help-decisions"`, "the block carries its help sheet")
}

// Agent-written text in a decision is shown as text, never as markup.
func TestQuestionsPanel_DecisionAgentTextEscaped(t *testing.T) {
	p := `<img src=x onerror=alert(1)><script>alert(1)</script>[x](javascript:alert(1))`
	at := time.Now()
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: p, Why: p, Recommended: p, AskedBy: p, Answer: p, AnsweredWith: model.AnswerChat, AnsweredAt: &at},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.NotContains(t, out, "<img src=x")
	assert.NotContains(t, out, "<script>alert(1)")
	assert.NotContains(t, out, "<a href=\"javascript:")
	assert.Contains(t, out, "&lt;img src=x")
}

// A different answer keeps the recommendation next to it: that is the
// interesting part of a decision.
func TestQuestionsPanel_DecisionKeepsRecommendationWhenAnswerDiffers(t *testing.T) {
	at := time.Now()
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: "Gap?", Recommended: "90 min", Answer: "120 min", AnsweredWith: model.AnswerChat, AnsweredAt: &at},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.Contains(t, out, "Recommended:")
	assert.Contains(t, out, "90 min")
	assert.Contains(t, out, "120 min")
}
