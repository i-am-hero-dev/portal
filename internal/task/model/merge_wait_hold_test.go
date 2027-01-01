package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

// A session that resolves the conflict is not waiting for the owner.
func TestNewHold_AnOvertakenMergeQuestion(t *testing.T) {
	asked := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	tk := &model.Task{Status: model.StatusInProgress, Questions: []model.Question{{ID: "Q1", SessionID: "one", AskedAt: asked, MergePR: &model.PullRef{Repo: "acme/shop", Number: 4}}}}
	assert.True(t, model.NewHold(tk, asked).Asks("one", false))
	tk.StatusHistory = []model.StatusChange{{To: model.StatusInProgress, ConflictBack: true, ChangedAt: asked.Add(time.Hour)}}
	assert.False(t, model.NewHold(tk, asked).Asks("one", false))
}
