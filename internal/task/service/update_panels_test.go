package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

func TestUpdatePanels(t *testing.T) {
	value := "changed"
	links := []model.Link{}
	for _, tc := range []struct {
		name      string
		input     task.UpdateInput
		oldStatus string
		status    string
		extra     []string
	}{
		{name: "title", input: task.UpdateInput{Title: &value}, extra: []string{"review", "dependency"}},
		{name: "description", input: task.UpdateInput{Description: &value}, extra: []string{"description", "review"}},
		{name: "set source", input: task.UpdateInput{Source: &model.Source{}}, extra: []string{"source"}},
		{name: "clear source", input: task.UpdateInput{ClearSource: true}, extra: []string{"source"}},
		{name: "clear links", input: task.UpdateInput{Links: &links}, extra: []string{"links", "activity"}},
		{name: "clear dependencies", input: task.UpdateInput{DependsOn: []string{}}, extra: []string{"schedule"}},
		{name: "review", oldStatus: model.StatusInProgress, status: model.StatusReview, extra: []string{"history", "activity", "review", "report"}},
		{name: "done", oldStatus: model.StatusReview, status: model.StatusDone, extra: []string{"history", "activity", "review", "report", "dependency", "questions"}},
		{name: "reopen", oldStatus: model.StatusDone, status: model.StatusTodo, extra: []string{"history", "activity", "review", "report", "dependency", "questions"}},
		{name: "cancel", oldStatus: model.StatusTodo, status: model.StatusCancelled, extra: []string{"history", "activity", "review", "report", "dependency", "questions"}},
		{name: "unchanged status", oldStatus: model.StatusDone, status: model.StatusDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := append([]string{"head"}, tc.extra...)
			assert.ElementsMatch(t, want, updatePanels(&tc.input, tc.oldStatus != tc.status, tc.oldStatus, tc.status))
		})
	}
}
