package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func closedByModels(at time.Time) Question {
	return Question{
		ID: "Q1", Text: "May I?", Why: "why", Tried: "tried", Recommended: "yes", OwnerHands: "the yes", Kind: KindAccess,
		MergePR: &PullRef{Repo: "acme/shop", Number: 4}, AskedBy: "claude", SessionID: "s", OwnerID: "o", Replaces: "Q0",
		Positions: []Position{{Model: "Claude"}, {Model: "Codex"}}, RecordedBy: "codex", Answer: "done already",
		AnsweredWith: AnswerMoot, AnsweredAt: &at,
	}
}

func TestTask_AskAgain(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	task := func() *Task {
		return &Task{Key: "DEMO-1", Status: StatusReview, QuestionSeq: 1, Questions: []Question{closedByModels(at)}}
	}
	got, err := task().AskAgain("Q1", "alice", at)
	require.NoError(t, err)
	assert.Equal(t, Question{
		ID: "Q2", AsksAgain: "Q1", AskedBy: "alice", AskedAt: at, Text: "May I?", Why: "why", Tried: "tried", Recommended: "yes",
		OwnerHands: "the yes", Kind: KindAccess, MergePR: &PullRef{Repo: "acme/shop", Number: 4},
	}, got)
	require.ErrorContains(t, got.MayEnd(""), "asked for it again", "agents do not close it a second time")
	cancelled := &Task{Status: StatusCancelled, Questions: []Question{got}, StatusHistory: []StatusChange{{From: StatusReview, To: StatusCancelled, ChangedAt: at.Add(time.Second)}}}
	assert.Equal(t, []string{"Q2"}, cancelled.CancelMoot(), "a cancel still closes it")

	for name, c := range map[string]struct {
		change func(*Task)
		qid    string
		why    string
	}{
		"no such question":  {func(*Task) {}, "Q9", "no question Q9"},
		"open":              {func(t *Task) { t.Questions[0].AnsweredAt, t.Questions[0].AnsweredWith = nil, "" }, "Q1", "only a question"},
		"answered":          {func(t *Task) { t.Questions[0].AnsweredWith = AnswerOwn }, "Q1", "only a question"},
		"closed by iamhero": {func(t *Task) { t.Questions[0].RecordedBy = "" }, "Q1", "only a question"},
		"done":              {func(t *Task) { t.Status = StatusDone }, "Q1", "open the task again"},
		"cancelled":         {func(t *Task) { t.Status = StatusCancelled }, "Q1", "open the task again"},
		"asked again, answered since": {func(t *Task) {
			t.Questions = append(t.Questions, Question{ID: "Q2", AsksAgain: "Q1", AnsweredAt: &at})
		}, "Q1", "already, as Q2"},
		"full": {func(t *Task) {
			for i := len(t.Questions); i < MaxQuestions; i++ {
				t.Questions = append(t.Questions, Question{ID: fmt.Sprintf("Q%d", i+1)})
			}
		}, "Q1", "at most 30"},
	} {
		tk := task()
		c.change(tk)
		_, err = tk.AskAgain(c.qid, "alice", at)
		assert.ErrorContains(t, err, c.why, name)
	}
}
