package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

func TestMergeQuestion_AfterAConflict(t *testing.T) {
	asked := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	question := func(at time.Time) model.Question {
		return model.Question{ID: "Q1", AskedAt: at, MergePR: &model.PullRef{Repo: "acme/shop", Number: 4}}
	}
	back := model.StatusChange{From: model.StatusReview, To: model.StatusInProgress, ConflictBack: true, ChangedAt: asked.Add(time.Hour)}
	handedOver := model.StatusChange{From: model.StatusInProgress, To: model.StatusReview, ChangedAt: asked.Add(2 * time.Hour)}
	returned := model.StatusChange{From: model.StatusReview, To: model.StatusInProgress, ChangedAt: asked.Add(150 * time.Minute)}
	none := func(bson.ObjectID) string { return "" }
	for name, c := range map[string]struct {
		status  string
		history []model.StatusChange
		askedAt time.Time
		holds   int  // reasons for a hold
		waits   bool // for the owner, as the hand-out and the review lists see it
	}{
		"before any conflict":            {model.StatusReview, nil, asked, 1, true},
		"in the conflict back":           {model.StatusInProgress, []model.StatusChange{back}, asked, 0, false},
		"handed over again":              {model.StatusReview, []model.StatusChange{back, handedOver}, asked, 0, true},
		"asked again after it":           {model.StatusReview, []model.StatusChange{back, handedOver}, asked.Add(3 * time.Hour), 1, true},
		"sent back by a review after it": {model.StatusInProgress, []model.StatusChange{back, handedOver, returned}, asked, 0, false},
		"back in todo after it":          {model.StatusTodo, []model.StatusChange{back}, asked, 0, false},
	} {
		tk := &model.Task{Status: c.status, StatusHistory: c.history, Questions: []model.Question{question(c.askedAt)}}
		assert.Len(t, tk.HeldReasons(none, asked), c.holds, name)
		w := model.NewReviewWait(tk, nil, nil)
		assert.Equal(t, c.waits, w != nil && w.Owner, name)
		assert.Equal(t, c.waits, tk.OwnerHolds() == 1, name)
		assert.Equal(t, 1, tk.OpenQuestions(), "%s: it stays open", name)
	}
}
