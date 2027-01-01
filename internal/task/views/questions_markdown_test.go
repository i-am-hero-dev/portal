package views

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestQuestionsPanel_Markdown(t *testing.T) {
	field := func(name string) string {
		return "See [" + name + "](https://example.com/" + name + "):\n\n- `code-" + name + "`\n- DEMO-1"
	}
	at := time.Now()
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: field("text"), Why: field("why"), Tried: field("tried"), Recommended: field("rec")},
		{ID: "Q2", Text: field("text2"), Why: field("why2"), Recommended: field("rec2"), Answer: field("answer"), AnsweredWith: model.AnswerOwn, AnsweredAt: &at},
		{ID: "Q3", Text: "**Split** [it](https://example.com/moot)?", Answer: "x", AnsweredWith: model.AnswerMoot, AnsweredAt: &at},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	names := []string{"text", "why", "tried", "rec", "text2", "why2", "rec2", "answer"}
	for _, name := range names {
		assert.Contains(t, out, `<a href="https://example.com/`+name+`" target="_blank" rel="noopener noreferrer">`+name+`</a>`)
		assert.Contains(t, out, "<li><code>code-"+name+"</code></li>")
	}
	assert.Equal(t, len(names), strings.Count(out, `<a href="/t/DEMO-1"`))
	assert.Equal(t, len(names), strings.Count(out, `t-q-md" hx-boost="false"`), "a boosted link would load its page into the block")
	assert.Contains(t, out, "Split it? · closed by the system", "one line, no markdown signs")
}

func TestQuestionsPanel_UnsafeText(t *testing.T) {
	p := "<script>alert(1)</script>\n\n[x](javascript:alert(2)) <javascript:alert(3)> <b onclick=f()>b</b>"
	at := time.Now()
	tk := &model.Task{ID: bson.NewObjectID(), Questions: []model.Question{
		{ID: "Q1", Text: p, Why: p, Tried: p, Recommended: p, AskedBy: p},
		{ID: "Q2", Text: p, Why: p, Recommended: p, Answer: p, AnsweredWith: model.AnswerOwn, AnsweredAt: &at},
		{ID: "Q3", Text: p, Answer: p, AnsweredWith: model.AnswerMoot, AnsweredAt: &at},
	}}
	out := renderSource(t, QuestionsPanel(NewQuestionsData(tk)))
	assert.NotContains(t, out, "<script")
	assert.NotContains(t, out, `href="javascript:`)
	assert.NotContains(t, out, "<b onclick")
	assert.Contains(t, out, "&lt;script&gt;alert(1)", "the owner sees that it was there")
}
