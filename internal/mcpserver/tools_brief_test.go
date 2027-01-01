package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

func decided(at int, byType, by, body string) *taskmodel.Comment {
	return &taskmodel.Comment{ID: bson.NewObjectID(), Type: taskmodel.CommentDecision, AuthorType: byType, AuthorName: by, Body: body, CreatedAt: time.Unix(int64(at), 0)}
}

func TestBriefOf_Decisions(t *testing.T) {
	all := make([]*taskmodel.Comment, 0, 12)
	for i := range 4 {
		all = append(all, decided(10*i, "agent", "claude", fmt.Sprintf("## Topic %d\nproposal", i)), decided(10*i+1, "agent", "Codex", "Agree"))
	}
	all = append(all, decided(35, "user", "", "the owner's word on it"), decided(36, "user", "", "the owner changed it"), decided(50, "agent", "claude", "nobody answered this"))
	deleted, now := decided(60, "user", "", "taken back"), time.Unix(61, 0)
	deleted.DeletedAt = &now
	all = append(all, deleted)

	b := briefOf(all, &taskmodel.Task{})
	require.Len(t, b.Decisions, 3)
	require.Len(t, b.Decisions[0].Comments, 1)
	assert.Equal(t, "the owner changed it", b.Decisions[0].Comments[0].Body)
	assert.Equal(t, []string{all[7].ID.Hex(), all[8].ID.Hex()}, b.Decisions[0].Replaces)
	assert.Equal(t, "## Topic 2\nproposal", b.Decisions[1].Comments[0].Body, "a changed decision displaces no other topic")
	assert.Equal(t, "Agree", b.Decisions[1].Comments[1].Body)
	assert.Equal(t, "## Topic 1\nproposal", b.Decisions[2].Comments[0].Body)
	assert.Equal(t, 1, b.LeftOut.Decisions)
	assert.Nil(t, b.Review)
	assert.Nil(t, b.SpecReview)
}

func TestBriefOf_ReviewThatCounts(t *testing.T) {
	back := &taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "counts", SHA: "a1"}}
	late := &taskmodel.Comment{ID: bson.NewObjectID(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "late", Late: true}}
	b := briefOf([]*taskmodel.Comment{back, late}, &taskmodel.Task{})
	require.NotNil(t, b.Review)
	assert.Equal(t, "counts", b.Review.Summary)
	assert.Equal(t, 1, b.LeftOut.Reviews)
	assert.False(t, b.Review.HandedOverSince)

	handed := &taskmodel.Comment{Report: &taskmodel.Report{State: taskmodel.ReportReadyForReview}}
	assert.True(t, briefOf([]*taskmodel.Comment{back, handed}, &taskmodel.Task{}).Review.HandedOverSince)
}

func TestBriefQuestions(t *testing.T) {
	now, long := time.Unix(1, 0), func(n int) string { return strings.Repeat("ї", n) }
	returned := taskmodel.Question{ID: "Q1", Text: long(1000), Recommended: long(2000), Triage: &taskmodel.QuestionTriage{State: taskmodel.TriageReturned, Reason: long(500), DuplicateTask: "DEMO-7", DuplicateID: "Q2"}}
	open := func(id string, n int) taskmodel.Question {
		return taskmodel.Question{ID: id, Text: long(n), OwnerHands: long(300), Positions: []taskmodel.Position{{Text: long(700)}, {Text: long(700)}}}
	}
	ask := func(q ...taskmodel.Question) ([]QuestionView, BriefLeftOut) {
		var out BriefLeftOut
		got := openQuestions(&taskmodel.Task{Questions: q}, &cutter{out: &out})
		return got, out
	}

	got, out := ask(returned, taskmodel.Question{ID: "Q2", Text: long(1000), Answer: long(4000), AnsweredAt: &now}, open("Q3", 1000))
	require.Len(t, got, 1)
	assert.Equal(t, "Q3", got[0].ID)
	assert.Equal(t, long(1000), got[0].Text, "closed ones use nothing up")
	assert.Equal(t, long(300), got[0].OwnerHands)
	assert.Equal(t, BriefLeftOut{Closed: []string{"Q1", "Q2"}}, out)

	got, out = ask(open("Q1", 1000), open("Q2", 1000), open("Q3", 1000), open("Q4", 1000))
	assert.Equal(t, []string{"questions"}, out.Cut, "owner_hands counts: 4 times 1300 characters")
	raw, err := json.Marshal(got)
	require.NoError(t, err)
	assert.Less(t, utf8.RuneCount(raw), briefQuestions+4*100, "the whole answer, with its field names")
}

func TestCutter(t *testing.T) {
	var out BriefLeftOut
	c := cutter{out: &out}
	c.part("a", 5)
	assert.Equal(t, "їїї", c.cut("їїї"))
	assert.Equal(t, "12…", c.cut("123"))
	assert.Equal(t, "…", c.cut("4"))
	assert.Empty(t, c.cut(""), "nothing is cut from an empty text")
	c.part("b", 1)
	assert.Equal(t, "1", c.cut("1"))
	assert.Equal(t, []string{"a"}, out.Cut)
}

// Codex waited for the word of Claude on a prompt of iamhero, so that word decided it.
func TestBriefOf_APromptThatCodexHeld(t *testing.T) {
	prompt, yes := decided(1, "agent", "iamhero", "Accept it?"), decided(2, "agent", "claude", "Agree")
	prompt.AuthorID = taskmodel.ReviewLimitAuthor
	said := []*taskmodel.Comment{prompt, yes}
	assert.Empty(t, briefOf(said, &taskmodel.Task{}).Decisions)
	held := &taskmodel.Task{PromptHolds: taskmodel.Prompts{prompt.ID.Hex(): taskmodel.ModelCodex}}
	assert.Len(t, briefOf(said, held).Decisions, 1)
}
