package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func limitSaid(at time.Time, reviewer, verdict, sha string) *Comment {
	return &Comment{ID: bson.NewObjectID(), Type: CommentReview, AuthorID: reviewer, CreatedAt: at,
		Review: &Review{Verdict: verdict, SHA: sha, FollowUpTask: "DEMO-2"}}
}

// Four backs of two reviewers on three commits, each filed to a follow-up task, over midnight.
func TestLimitedBacks_EveryBackOfADayCounts(t *testing.T) {
	start := time.Date(2026, 12, 31, 23, 40, 0, 0, time.UTC)
	at := func(m int) time.Time { return start.Add(time.Duration(m) * time.Minute) }
	comments := []*Comment{
		limitSaid(at(4), "t#codex-1", ReviewBack, "aaaaaaa1"),
		limitSaid(at(47), "t#codex-2", ReviewBack, "aaaaaaa2"),
		limitSaid(at(63), "t#codex-3", ReviewBack, "aaaaaaa3"),
		limitSaid(at(64), "reviewer", ReviewBack, "aaaaaaa3"),
	}
	backs, _ := (&Task{}).LimitedBacks(comments[:3], nil, at(70))
	assert.Nil(t, backs, "three backs")
	backs, ask := (&Task{}).LimitedBacks(comments, nil, at(70))
	assert.Len(t, backs, 4)
	assert.Nil(t, ask)
}

// A check gives an ok on the commit that another reviewer sent back.
func TestLimitedBacks_AnOkDoesNotLift(t *testing.T) {
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m-60) * time.Minute) }
	var comments []*Comment
	for i, sha := range []string{"aaaaaaa1", "aaaaaaa2", "aaaaaaa3", "aaaaaaa4"} {
		comments = append(comments, limitSaid(at(i), "t#codex-1", ReviewBack, sha))
	}
	ask := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorID: ReviewLimitAuthor, AuthorType: "agent", CreatedAt: at(5)}
	comments = append(comments, ask, limitSaid(at(6), "reviewer", ReviewOK, "aaaaaaa4"))
	backs, open := (&Task{}).LimitedBacks(comments, nil, now)
	assert.Len(t, backs, 4)
	assert.Same(t, ask, open, "the question stays the one to answer")
}

// A second reviewer of the commit does not start a second round, unless only they block.
func TestLimitedBacks_ASecondReviewerOfACommit(t *testing.T) {
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m-60) * time.Minute) }
	var comments []*Comment
	for i, sha := range []string{"aaaaaaa1", "aaaaaaa2", "aaaaaaa3", "aaaaaaa4"} {
		comments = append(comments, limitSaid(at(i), "t#codex-1", ReviewBack, sha))
	}
	ask := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorID: ReviewLimitAuthor, AuthorType: "agent", CreatedAt: at(5)}
	person := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: "user", CreatedAt: at(8), Body: "go on, " + ask.ID.Hex()}
	second := limitSaid(at(6), "reviewer", ReviewBack, "aaaaaaa4")
	comments = append(comments, ask, second)
	_, open := (&Task{}).LimitedBacks(comments, nil, now)
	assert.Same(t, ask, open, "the same question")
	backs, _ := (&Task{}).LimitedBacks(append(comments, person), nil, now)
	assert.Nil(t, backs, "its answer holds for both")

	second.Review.Points = []ReviewPoint{{Severity: SeverityBlocker}}
	_, open = (&Task{}).LimitedBacks(comments, nil, now)
	assert.Nil(t, open, "a blocker the question does not know")

	second.Review.Points, second.Review.SHA = nil, "bbbbbbb1"
	backs, _ = (&Task{}).LimitedBacks(append(comments, person), nil, now)
	assert.Len(t, backs, 5, "other work needs another decision")
}

// A back on a report counts like one on a commit, grouped by the report.
func TestLimitedBacks_Reports(t *testing.T) {
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m-60) * time.Minute) }
	of := func(m int, report bson.ObjectID, points ...ReviewPoint) *Comment {
		c := limitSaid(at(m), "t#codex-1", ReviewBack, "")
		c.Review.Report, c.Review.Points = report, points
		return c
	}
	var comments []*Comment
	last := bson.NewObjectID()
	for i, report := range []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID(), last, last} {
		var points []ReviewPoint
		if i == 2 {
			points = []ReviewPoint{{Severity: SeverityBlocker}}
		}
		comments = append(comments, of(i, report, points...))
	}
	backs, _ := (&Task{}).LimitedBacks(comments, nil, now)
	assert.Len(t, backs, 4)

	ask := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorID: ReviewLimitAuthor, AuthorType: "agent", CreatedAt: at(5)}
	comments = append(comments, ask, of(6, last, ReviewPoint{Severity: SeverityBlocker}))
	_, open := (&Task{}).LimitedBacks(comments, nil, now)
	assert.Same(t, ask, open, "an earlier back of that report had the blocker the question names")

	_, open = (&Task{}).LimitedBacks(append(comments, of(7, bson.NewObjectID())), nil, now)
	assert.Nil(t, open, "another report needs its own question")
}

// A question covers the work of the back it followed: an earlier head or report that comes
// back after its answer needs one of its own.
func TestLimitedBacks_AQuestionCoversItsOwnWork(t *testing.T) {
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m-60) * time.Minute) }
	blocker := []ReviewPoint{{Severity: SeverityBlocker}}
	reports := []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()}
	commits := []string{"aaaaaaa1", "bbbbbbb1", "ccccccc1", "ddddddd1"}
	for name, of := range map[string]func(m, work int) *Comment{
		"commits": func(m, work int) *Comment { return limitSaid(at(m), "t#codex-1", ReviewBack, commits[work]) },
		"reports": func(m, work int) *Comment {
			c := limitSaid(at(m), "t#codex-1", ReviewBack, "")
			c.Review.Report = reports[work]
			return c
		},
	} {
		var comments []*Comment
		for i := range 4 {
			comments = append(comments, of(i, i))
		}
		comments[0].Review.Points = blocker
		ask := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorID: ReviewLimitAuthor, AuthorType: "agent", CreatedAt: at(5)}
		person := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: "user", CreatedAt: at(6), Body: "go on, " + ask.ID.Hex()}
		comments = append(comments, ask, person)
		for again, points := range map[string][]ReviewPoint{"a should": nil, "its blocker again": blocker} {
			back := of(8, 0)
			back.Review.Points = points
			backs, open := (&Task{}).LimitedBacks(append(comments[:len(comments):len(comments)], back), nil, now)
			assert.Len(t, backs, 5, name+", "+again)
			assert.Nil(t, open, name+", "+again)
		}
		backs, _ := (&Task{}).LimitedBacks(append(comments[:len(comments):len(comments)], of(8, 3)), nil, now)
		assert.Nil(t, backs, name+": the work the question is about stays settled")
	}
}

// A back stored while the question was written is not what it asks about.
func TestLimitedBacks_ABackBetweenTheReadAndTheQuestion(t *testing.T) {
	now := time.Date(2027, 1, 1, 2, 0, 0, 0, time.UTC)
	at := func(m int) time.Time { return now.Add(time.Duration(m-60) * time.Minute) }
	var comments []*Comment
	for i, sha := range []string{"aaaaaaa1", "bbbbbbb1", "ccccccc1", "ddddddd1"} {
		c := limitSaid(at(i), "t#codex-1", ReviewBack, sha)
		c.ID = bson.NewObjectID()
		comments = append(comments, c)
	}
	ask := &Comment{ID: QuestionID(comments[3].ID), Type: CommentDecision, AuthorID: ReviewLimitAuthor, AuthorType: "agent", CreatedAt: at(8)}
	person := &Comment{ID: bson.NewObjectID(), Type: CommentDecision, AuthorType: "user", CreatedAt: at(9), Body: "go on, " + ask.ID.Hex()}
	for name, sha := range map[string]string{"other work": "ccccccc1", "a first blocker on that work": "ddddddd1"} {
		between := limitSaid(at(5), "reviewer", ReviewBack, sha)
		between.Review.Points = []ReviewPoint{{Severity: SeverityBlocker}}
		backs, open := (&Task{}).LimitedBacks(append(comments[:4:4], between, ask, person), nil, now)
		assert.Len(t, backs, 5, name)
		assert.Nil(t, open, name)
	}
	backs, _ := (&Task{}).LimitedBacks(append(comments[:4:4], ask, person), nil, now)
	assert.Nil(t, backs)
}
