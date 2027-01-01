//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// An answer of the owner after the ok may ask for a step. What is missing says that it
// came, whatever its words are.
func TestStuck_AnAnswerCameAfterTheOk(t *testing.T) {
	r := newHand(t)
	answered := func(id, with string, ago time.Duration) taskmodel.Question {
		at := r.now.Add(-ago)
		return taskmodel.Question{ID: id, Text: "May I publish v0.0.14?", Answer: "Yes", AnsweredWith: with, AnsweredAt: &at}
	}
	asked := func(qs ...taskmodel.Question) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) { k.Questions = qs }
	}
	const own, before = taskmodel.AnswerOwn, 200 * time.Minute // the ok is 179 minutes old
	r.stuckReviewed("DEMO-20", asked(answered("Q1", own, time.Hour)))
	r.stuckReviewed("DEMO-21", asked(answered("Q1", own, before)))
	r.stuckReviewed("DEMO-22", asked(answered("Q1", own, before), answered("Q2", taskmodel.AnswerRecommended, time.Hour), answered("Q3", taskmodel.AnswerChat, time.Hour)))
	r.stuckReviewed("DEMO-23", asked(answered("Q1", taskmodel.AnswerMoot, time.Hour), answered("Q2", taskmodel.AnswerAgreed, time.Hour)))
	again := r.stuckReviewed("DEMO-24", asked(answered("Q1", own, time.Hour)))
	r.says(again, taskmodel.ReviewOK, r.now.Add(-20*time.Minute))
	unknown := r.stuckReviewed("DEMO-28", asked(answered("Q1", own, time.Hour)))
	r.comment(unknown, &taskmodel.Comment{CreatedAt: r.now.Add(-20 * time.Minute), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, ReviewerUnknown: true}})
	r.stuckReviewed("DEMO-25", func(k *taskmodel.Task) {
		asked(answered("Q1", own, time.Hour))(k)
		k.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "manual", Text: "It answers"}}
	})
	r.stuckReviewed("DEMO-26", func(k *taskmodel.Task) {
		asked(answered("Q1", own, time.Hour))(k)
		k.Assignment = &taskmodel.Assignment{SessionID: "s1", AssignedAt: r.now, ExpiresAt: r.now.Add(5 * time.Hour)}
	})
	r.stuckReviewed("DEMO-27", func(k *taskmodel.Task) {
		asked(answered("Q1", own, time.Hour))(k)
		k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: r.now.Add(5 * time.Hour)}
	})

	got := r.stuckAt(r.now, "DEMO-1")
	for key, want := range map[string]string{
		"DEMO-20": "The owner answer Q1 came after the ok",
		"DEMO-21": "", // answered before the ok
		"DEMO-22": "The owner answers Q2, Q3 came after the ok",
		"DEMO-23": "", // the owner did not answer
		"DEMO-24": "", // a later ok knows the answer
		"DEMO-25": "Missing is a passing answer to manual scenario S1. The owner answer Q1 came after the ok",
		"DEMO-28": "The owner answer Q1 came after the ok", // an ok of an unknown reviewer does not count
	} {
		assert.Equal(t, model.EventUnclosed, got[key].Kind, key)
		assert.Equal(t, want, got[key].Detail, key)
	}
	assert.NotContains(t, got, "DEMO-26", "a session was handed the step")
	assert.NotContains(t, got, "DEMO-27", "a session is at it")
}

// An answer after the ok is an event, and the task stands still since that answer: a run
// that was told of the task before does not know it.
func TestStuck_AnAnswerIsSinceThen(t *testing.T) {
	r := newHand(t)
	k := r.stuckReviewed("DEMO-20", nil)
	at := r.now.Truncate(time.Millisecond)
	assert.True(t, r.stuckAt(r.now, "DEMO-1")["DEMO-20"].At.Before(at))
	r.change(k, bson.M{"questions": []taskmodel.Question{{ID: "Q1", Text: "May I?", Answer: "Yes", AnsweredWith: taskmodel.AnswerOwn, AnsweredAt: &at}}})
	got := r.stuckAt(r.now.Add(time.Hour), "DEMO-1")["DEMO-20"]
	assert.WithinDuration(t, at, got.At, time.Millisecond)
	assert.Contains(t, r.between(at.Add(-time.Second), at.Add(time.Second)), string(model.EventAnswer)+" DEMO-20")
}
