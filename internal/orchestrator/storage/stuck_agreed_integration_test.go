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

// A question asked after an Agree is named to the next heartbeat until a new round starts.
func TestStuck_AQuestionAskedAfterAnAgreement(t *testing.T) {
	type said struct {
		by, body string
		after    time.Duration // from the moment of the question
	}
	pair := []said{{"claude#1", "A or B? A.", -2 * time.Hour}, {"codex-run-1", "Agree with A", -time.Hour}}
	for name, c := range map[string]struct {
		said   []said
		status string
		change func(*taskmodel.Question)
		named  bool
	}{
		"agreed, then asked":            {said: pair, named: true},
		"of a kind two models settle":   {said: pair, change: func(q *taskmodel.Question) { q.OwnerHands, q.Kind = "yes", taskmodel.KindPermission }, named: true},
		"only the owner gives it":       {said: pair, change: func(q *taskmodel.Question) { q.OwnerHands, q.Kind = "a key", taskmodel.KindSecret }},
		"answered":                      {said: pair, change: func(q *taskmodel.Question) { at := q.AskedAt; q.AnsweredAt = &at }},
		"the task is not on hold":       {said: pair, status: taskmodel.StatusTodo},
		"the new comment is answered":   {said: append(pair[:2:2], said{"claude#1", "Q1: A?", time.Second}, said{"codex-run-2", "B is better", 2 * time.Second})},
		"the new comment still waits":   {said: append(pair[:2:2], said{"claude#1", "Q1: A?", time.Second}), named: true},
		"a person wrote since":          {said: append(pair[:2:2], said{"person", "Keep A", time.Second})},
		"the other model did not agree": {said: []said{pair[0], {"codex-run-1", "B is better", -time.Hour}}},
		"one model alone":               {said: []said{pair[0], {"claude#2", "Agree", -time.Hour}}},
		"no comments":                   {},
		"a dispute after an agreement":  {said: pair, change: func(q *taskmodel.Question) { q.Positions = []taskmodel.Position{{CommentID: "x"}, {CommentID: "y"}} }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			asked := r.now.Add(-time.Minute)
			q := taskmodel.Question{ID: "Q1", Text: "A?", AskedAt: asked}
			if c.change != nil {
				c.change(&q)
			}
			status := c.status
			if status == "" {
				status = taskmodel.StatusHold
			}
			k := r.stuckPut("DEMO-2", status, func(k *taskmodel.Task) { k.Questions = []taskmodel.Question{q} })
			for _, s := range c.said {
				if s.by != "person" {
					r.decides(k, s.by, asked.Add(s.after), s.body)
					continue
				}
				r.insert("task_comments", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "type": taskmodel.CommentDecision,
					"authorType": "user", "body": s.body, "createdAt": asked.Add(s.after)})
			}
			ev, ok := r.stuckAt(r.now, "DEMO-1")["DEMO-2"]
			assert.Equal(t, c.named, ok && ev.Kind == model.EventAgreedAsked)
			if c.named {
				assert.Equal(t, "Q1", ev.Detail)
			}
		})
	}
}
