package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStepFrom(t *testing.T) {
	work := StatusChange{From: StatusReview, To: StatusInProgress, SentBackAt: "abc"}
	unheld := StatusChange{From: StatusInProgress, To: StatusTodo, Reason: NobodyHoldsIt}
	task := &Task{Status: StatusTodo, StatusHistory: []StatusChange{work, unheld}}

	assert.Equal(t, StatusInProgress, task.StepFrom(true))
	assert.Equal(t, StatusTodo, task.StepFrom(false), "only the merge asks from the work")
	task.StatusHistory[1].Reason = "" // somebody put it to todo
	assert.Equal(t, StatusTodo, task.StepFrom(true))
}
