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
	assert.Contains(t, out, "<h2 id=\"decisions-h\" tabindex=\"-1\">Decisions</h2>")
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
		{ID: "Q1", Text: "Pause between retries?", Answer: "120 min", AnsweredWith: model.AnswerChat, AnsweredAt: &at, AskedBy: "Claude <b>x</b>"},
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
	assert.Contains(t, out, "why: ")
	assert.Contains(t, out, "<p>public mirror</p>")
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

func TestQuestionsPanel_Tried(t *testing.T) {
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: "Repo or vault?", Why: "public mirror", Tried: "docs name <b>no</b> place", Recommended: "private repo", AskedBy: "Claude"},
	}}
	assert.Contains(t, renderSource(t, QuestionsPanel(NewQuestionsData(tk))), "<p>docs name &lt;b&gt;no&lt;/b&gt; place</p>")
	tk.Questions[0].Tried = ""
	assert.NotContains(t, renderSource(t, QuestionsPanel(NewQuestionsData(tk))), "checked first:", "a question asked before the field existed")
}

// The owner reads both sides of a disagreement, and what only they can give. An
// agreed decision says that the owner did not take it.
func TestQuestionsPanel_Positions(t *testing.T) {
	at, p := time.Now(), `<img src=x onerror=alert(1)>`
	both := []model.Position{{Model: "Claude " + p, Text: "Keep them " + p}, {Model: "Codex", Text: "Delete them"}}
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: "Keep them?", Recommended: "Yes", Positions: both},
		{ID: "Q2", Text: "The key?", Recommended: "Send it", OwnerHands: "the mail key " + p},
		{ID: "Q3", Text: "Blue?", Answer: "Blue", Positions: both, AnsweredWith: model.AnswerAgreed, AskedAt: at, AnsweredAt: &at, AskedBy: "Claude"},
		{ID: "Q5", Text: "Install more?", Recommended: "Yes", OwnerHands: "the install", Kind: model.KindInstall, Positions: both},
		{ID: "Q4", Text: "Install it?", Answer: "Yes", AskedAt: at.Add(-time.Hour), Positions: both, AnsweredWith: model.AnswerAgreed, AnsweredAt: &at, AskedBy: "Claude", RecordedBy: "the orchestrator"},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.Contains(t, out, "Codex says:")
	assert.Contains(t, out, "Delete them")
	assert.Contains(t, out, "only you can give:")
	assert.Equal(t, 1, strings.Count(out, "Never type a secret here"))
	assert.Contains(t, out, "you were not asked · agreed by Claude")
	assert.Contains(t, out, "the models disagree, it needs your yes:")
	assert.Contains(t, out, "closed without your answer · agreed by Claude")
	assert.Contains(t, out, "recorded by the orchestrator", "not by who asked")
	assert.NotContains(t, out, "<img src=x")
}
