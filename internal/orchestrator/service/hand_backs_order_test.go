package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// One free session gets the most important back, also when it wrote the commit of another,
// and a back with an open pull request before a more important one without.
func TestHandBacks_WhichFirst(t *testing.T) {
	r := newHand(t, "author")
	high := r.back("DEMO-81", taskmodel.PriorityHigh, "")
	r.back("DEMO-82", taskmodel.PriorityLow, "author")
	r.sees("author")
	r.gives("author", high.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"author:DEMO-81"}, r.takers())

	r = newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityHigh, "")
	open := r.back("DEMO-82", taskmodel.PriorityLow, "")
	r.steps[open.Task.ID] = orchestrator.StepOpenPR
	r.sees("one")
	r.gives("one", open.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-82"}, r.takers())
}

// Nobody is free: nobody gets anything, and each task says why. Then the first one that goes
// free gets the most important that it may have.
func TestHandBacks_AllAreBusy(t *testing.T) {
	r := newHand(t, "one", "two")
	refused := r.back("DEMO-81", taskmodel.PriorityHigh, "")
	second := r.back("DEMO-82", taskmodel.PriorityLow, "two")
	r.backs[0].Refused = []string{"one"}
	r.sees()
	r.sees()
	r.look()
	assert.Empty(t, r.given)
	r.reason(refused.Task, "No session for tasks is free")
	r.reason(second.Task, "No session for tasks is free")
	r.sees("one")
	r.gives("one", second.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-82"}, r.takers())
}
