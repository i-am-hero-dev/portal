package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestFreeze_Decisions(t *testing.T) {
	asked, agreed := bson.NewObjectID(), bson.NewObjectID()
	epic := &taskmodel.Task{Title: "Price list", Questions: []taskmodel.Question{
		{ID: "Q1", Text: "Who edits?", Answer: "Everybody."},
		{ID: "Q2", Text: "Which currency?"},
		{ID: "Q3", Text: "Who edits, now?", Answer: "The owner.", Replaces: "Q1"},
		{ID: "Q4", Text: "Split it?", Answer: "no", AnsweredWith: taskmodel.AnswerMoot},
		{ID: "Q5", Text: "Which order?", Answer: "By name.", AnsweredWith: taskmodel.AnswerAgreed, Positions: []taskmodel.Position{{CommentID: asked.Hex()}, {CommentID: agreed.Hex()}}},
		{ID: "Q6", Text: "Who reads?", Replaces: "Q3"},
	}}
	said := []*taskmodel.Comment{
		{ID: asked, Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: "tok#1", Body: "By name or by price?"},
		{ID: agreed, Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: "tok#codex-1", Body: "Agree, by name."},
	}
	c := Freeze(epic, said, nil)
	var ids []string
	for _, it := range c.Items {
		ids = append(ids, it.ID)
	}
	assert.Equal(t, []string{ItemDescription, "Q3", "Q5"}, ids, "answered, not replaced, each once; an open question replaces nothing")
}

// A prompt of iamhero that Codex holds is settled by the word of Claude, not by its own.
func TestFreeze_APromptThatCodexHolds(t *testing.T) {
	prompt := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: taskmodel.ReviewLimitAuthor, Body: "Go on?", CreatedAt: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)}
	epic := &taskmodel.Task{PromptHolds: taskmodel.Prompts{prompt.ID.Hex(): taskmodel.ModelCodex}}
	for author, items := range map[string]int{"tok#codex-1": 1, "tok#1": 2} {
		reply := &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: "agent", AuthorID: author, Body: "Agree, go on.", CreatedAt: prompt.CreatedAt.Add(time.Minute)}
		assert.Len(t, Freeze(epic, []*taskmodel.Comment{prompt, reply}, nil).Items, items, author)
	}
}

func TestContract_Same(t *testing.T) {
	of := func(moves int, items ...Item) *Contract {
		return &Contract{Items: items, Children: []Child{{Key: "DEMO-2", Moves: moves}}}
	}
	a, b := Item{ID: "S1", Text: "a"}, Item{ID: "S2", Text: "b"}
	assert.True(t, of(1, a, b).Same(of(1, a, b)))
	assert.False(t, of(1, a).Same(of(1, a, b)), "a line went away")
	assert.False(t, of(1, a, b).Same(of(1, a)), "a line came")
	assert.False(t, of(2, a).Same(of(1, a)), "a subtask moved")
	assert.False(t, of(1, a).Same(&Contract{Items: []Item{a}}), "a subtask came")
	assert.False(t, of(1, a, b).Same(of(1, a, Item{ID: "S2", Text: "old"})), "a line has another text")
	assert.True(t, of(1, a, b).Same(of(1, b, a)), "only the order")
}
