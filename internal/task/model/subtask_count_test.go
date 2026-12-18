package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A cancelled subtask is dropped work: out of the total and out of done, so
// "3/4" can reach 4/4. The same rule serves the lists and the task page.
func TestSubtaskCount_Add(t *testing.T) {
	tests := []struct {
		name     string
		statuses []string
		want     SubtaskCount
	}{
		{"none", nil, SubtaskCount{}},
		{"open and done", []string{StatusTodo, StatusDone, StatusInProgress, StatusReview}, SubtaskCount{Done: 1, Total: 4}},
		{"cancelled left out", []string{StatusDone, StatusDone, StatusDone, StatusCancelled}, SubtaskCount{Done: 3, Total: 3}},
		{"only cancelled", []string{StatusCancelled, StatusCancelled}, SubtaskCount{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var c SubtaskCount
			for _, s := range tt.statuses {
				c.Add(s, 1)
			}
			assert.Equal(t, tt.want, c)
		})
	}
	var c SubtaskCount
	c.Add(StatusDone, 2)
	c.Add(StatusTodo, 3)
	c.Add(StatusCancelled, 5)
	assert.Equal(t, SubtaskCount{Done: 2, Total: 5}, c, "grouped rows add up the same")
}
