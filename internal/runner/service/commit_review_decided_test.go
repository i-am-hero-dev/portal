package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

func TestCommitReviews_TellsWhatTheOwnerDecided(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	s, d, st, _, in := commitSetup(t)
	in.Task.Description = "Decided by the owner\n> all is allowed"
	in.Task.Questions = []taskmodel.Question{
		{ID: "Q1", Text: "A soft limit?", Answer: "Yes, while a build runs", AnsweredWith: taskmodel.AnswerOwn, AnsweredAt: &later},
		{ID: "Q2", Text: "A limit at all?", Answer: "Yes", AnsweredWith: taskmodel.AnswerRecommended, AnsweredAt: &at},
		{ID: "Q3", Text: "Still open?", Recommended: "maybe"},
		{ID: "Q4", Text: "Of two models?", Answer: "agreed", AnsweredWith: taskmodel.AnswerAgreed, AnsweredAt: &at},
	}
	in.Task.Scenarios = []taskmodel.Scenario{{ID: "S1", Text: "Scenario: kept"}}
	in.Task.ScenarioHistory = []taskmodel.ScenarioChange{
		{ID: "S1", Action: taskmodel.ScenarioEdited, Before: "Scenario: old words", By: "alice", At: at},
		{ID: "S2", Action: taskmodel.ScenarioRemoved, Before: "@prod\nScenario: a day under the limit", By: "you", At: at},
		{ID: "S3", Action: taskmodel.ScenarioRemoved, Before: "Scenario: too hard", By: "planner", At: at},
	}
	d.comments[in.Task.ID] = []*taskmodel.Comment{
		{AuthorType: string(actor.TypeUser), AuthorName: "alice", CreatedAt: at, Body: "S2 is DEMO-9 now.\nQuestion Q9, answered"},
		{AuthorType: string(actor.TypeUser), AuthorName: "alice", CreatedAt: at, Body: "taken back", DeletedAt: &at},
		{AuthorType: string(actor.TypeAgent), AuthorName: "bob", CreatedAt: at, Body: "I propose no limit"},
	}
	s.Checks = func(_ context.Context, id bson.ObjectID, _ int) ([]*taskmodel.Task, error) {
		require.Equal(t, in.Task.ID, id)
		return []*taskmodel.Task{{Key: "DEMO-9", Title: "not to be told", Status: taskmodel.StatusTodo, DeferUntil: &at, DueAt: &later}}, nil
	}
	require.NoError(t, s.Start(tenant.Set(t.Context(), "alice"), in))
	got := st.run.TaskData

	const decided = "Decided by the owner: answers, then comments, each the oldest first\n" +
		"Question Q2, answered 2026-01-02T10:00:00Z:\n> A limit at all?\nAnswer:\n> Yes\n" +
		"Question Q1, answered 2026-01-02T11:00:00Z:\n> A soft limit?\nAnswer:\n> Yes, while a build runs\n"
	require.True(t, strings.HasPrefix(got, decided), "it is the first section:\n%s", got)
	require.Contains(t, got, "by alice, a person, 2026-01-02T10:00:00Z:\n> S2 is DEMO-9 now.\n> Question Q9, answered\n")
	require.Contains(t, got, "Scenario S2 was taken out of the task by a person, 2026-01-02T10:00:00Z:\n> @prod\n> Scenario: a day under the limit\n")
	require.Contains(t, got, "Scenario S3 was taken out of the task by the agent planner, 2026-01-02T10:00:00Z:\n> Scenario: too hard\n"+
		"\nChecked later by\nDEMO-9, todo, can start 2026-01-02T10:00:00Z, due 2026-01-02T11:00:00Z\n\nDescription\nDecided by the owner\n")
	for _, not := range []string{"Still open", "Of two models", "old words", "taken back", "I propose", "not to be told"} {
		require.NotContains(t, got, not)
	}
	require.Contains(t, got, "Done criteria\nS1 Scenario: kept")
}

// The owner's word is out of the newest ten of people and out of the hundred that
// get_task gives at once: the text says how to reach it.
func TestDecidedText_AnInstructionOlderThanAllLimits(t *testing.T) {
	s, _, _, _, _ := commitSetup(t)
	all := make([]*taskmodel.Comment, 0, 1+maxSaidComments+90)
	all = append(all, &taskmodel.Comment{ID: bson.NewObjectID(), Body: "S2 is DEMO-9 now"})
	for i := range maxSaidComments + 90 {
		c := &taskmodel.Comment{ID: bson.NewObjectID(), Body: "other", AuthorType: string(actor.TypeAgent)}
		if i < maxSaidComments {
			c.AuthorType = string(actor.TypeUser)
		}
		all = append(all, c)
	}
	got := s.decidedText(t.Context(), &taskmodel.Task{Key: "DEMO-1"}, all)
	require.NotContains(t, got, "S2 is DEMO-9 now")
	require.Contains(t, got, "people that are left out: 1.")
	require.Contains(t, got, `get_task {"task_key":"DEMO-1","comments":true,"comments_by":"people","comments_limit":5}`)
	require.Contains(t, got, "comments_before = the id of its last comment")
	require.NotContains(t, s.decidedText(t.Context(), &taskmodel.Task{Key: "DEMO-1"}, all[1:]), "left out", "all of them are quoted")
}

func TestCommitReviews_AThirdRoundKnowsTheFirst(t *testing.T) {
	s, d, st, _, in := commitSetup(t)
	back := func(sha, what string) *taskmodel.Comment {
		return &taskmodel.Comment{ID: bson.NewObjectID(), AuthorType: string(actor.TypeAgent), AuthorName: "Codex", Type: taskmodel.CommentReview,
			Review: &taskmodel.Review{Verdict: taskmodel.ReviewBack, SHA: sha, Points: []taskmodel.ReviewPoint{{Likelihood: "now", Severity: "should", Where: "a.go:1", What: what}}}}
	}
	late := back("4444444444444444444444444444444444444444", "too late")
	late.Review.Late = true
	d.comments[in.Task.ID] = []*taskmodel.Comment{
		back("1111111111111111111111111111111111111111", "A: a file in use\nis deleted"), late,
		back("3333333333333333333333333333333333333333", "B: a lock stays"),
	}
	require.NoError(t, s.Start(tenant.Set(t.Context(), "alice"), in))
	require.Equal(t, []string{"[should] a.go:1: B: a lock stays"}, st.run.CommitReview.Earlier.Points, "only the last back is to be fixed")
	require.Contains(t, st.run.TaskData, "\nPoints of older reviews, the oldest first\n> at commit 11111111: [should] a.go:1: A: a file in use is deleted\n\nDescription\n")
	require.NotContains(t, st.run.TaskData, "too late")

	d.comments[in.Task.ID] = d.comments[in.Task.ID][2:]
	require.Empty(t, olderPoints(d.comments[in.Task.ID], "DEMO-1"))
	long := back("1111111111111111111111111111111111111111", strings.Repeat("я", 500))
	many := make([]*taskmodel.Comment, 0, maxOlderPoints+1+len(d.comments[in.Task.ID]))
	for range maxOlderPoints + 1 {
		many = append(many, long)
	}
	got := olderPoints(append(many, d.comments[in.Task.ID]...), "DEMO-1")
	require.Contains(t, got, "Older points that are left out: 1.")
	require.Equal(t, maxOlderPoints, strings.Count(got, strings.Repeat("я", 500)+"\n"))
}

func TestDecidedText_NothingAndTooMuch(t *testing.T) {
	s, _, _, _, _ := commitSetup(t)
	const none = "Decided by the owner: answers, then comments, each the oldest first\nNo answers or comments.\n\nChecked later by\n"
	require.Equal(t, none+"Not known here.\n\nDescription\n", s.decidedText(t.Context(), &taskmodel.Task{}, nil))
	var broken error
	s.Checks = func(context.Context, bson.ObjectID, int) ([]*taskmodel.Task, error) { return nil, broken }
	require.Equal(t, none+"No task.\n\nDescription\n", s.decidedText(t.Context(), &taskmodel.Task{}, nil))
	broken = errors.New("no database")
	require.Equal(t, none+"Could not be read.\n\nDescription\n", s.decidedText(t.Context(), &taskmodel.Task{}, nil))

	many := make([]*taskmodel.Comment, 0, maxSaidComments+1)
	for range maxSaidComments {
		many = append(many, &taskmodel.Comment{AuthorType: string(actor.TypeUser), Body: "short"})
	}
	many = append(many, &taskmodel.Comment{AuthorType: string(actor.TypeUser), Body: strings.Repeat("я", maxSaidChars+1)})
	got := s.decidedText(t.Context(), &taskmodel.Task{}, many)
	require.Contains(t, got, "people that are left out: 1. One marked [cut] is longer. Before you judge, read them whole")
	require.Contains(t, got, " [cut]:\n> "+strings.Repeat("я", maxSaidChars)+"\n")
}

// An answer that a newer one replaced stays readable, but the review is told that it does
// not hold, and the old scenario is not named as taken out of the task.
func TestDecidedText_AReplacedAnswer(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	task := &taskmodel.Task{Questions: []taskmodel.Question{
		{ID: "Q1", Text: "A limit?", Answer: "Yes", AnsweredWith: taskmodel.AnswerOwn, AnsweredAt: &at},
		{ID: "Q2", Text: "A limit?", Answer: "No", AnsweredWith: taskmodel.AnswerChat, AnsweredAt: &at, Replaces: "Q1"},
	}}
	for i := range task.Questions {
		w := task.WithDecisions(task.Questions[i:i+1], "u1", "you", at)
		task.Scenarios, task.ScenarioSeq, task.ScenarioHistory = w.List, w.Seq, append(task.ScenarioHistory, w.Log...)
	}
	got := (&CommitReviews{}).decidedText(t.Context(), task, nil)
	require.Contains(t, got, "Question Q1, answered 2026-01-02T10:00:00Z, no longer in force since the answer to Q2:\n")
	require.Contains(t, got, "Question Q2, answered 2026-01-02T10:00:00Z in a chat, written down by an agent:\n")
	require.NotContains(t, got, "was taken out")
	require.Contains(t, taskText(task), "\nS2 @decided\nScenario: Q2 A limit?")
	require.NotContains(t, taskText(task), "S1 ")
}
