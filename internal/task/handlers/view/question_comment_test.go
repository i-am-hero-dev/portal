package view

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

// The whole question stays in the quote: a list in it is not read as the answer.
func TestAnswerComment_QuotesEveryLine(t *testing.T) {
	q := &model.Question{ID: "Q1", Text: "Which?\n\n- one\n- two", Answer: "one", AnsweredWith: model.AnswerOwn}
	assert.Equal(t, "**Q1 answered**\n\n> Which?\n> \n> - one\n> - two\n\none", answerComment(q))
}
