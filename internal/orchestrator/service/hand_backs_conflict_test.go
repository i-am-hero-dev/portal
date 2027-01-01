package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// conflict is a back that a conflict made: no verdict, and its pull request is open.
func (r *handRig) conflict(key, priority, author string) orchestrator.UnheldBack {
	u := r.back(key, priority, author)
	r.backs[len(r.backs)-1].Conflict = true
	r.steps[u.Task.ID] = orchestrator.StepOpenPR
	return u
}

func TestHandBacks_AConflictGoesToAFreeAuthor(t *testing.T) {
	r := newHand(t, "other", "author")
	k := r.conflict("DEMO-81", taskmodel.PriorityMedium, "author")
	r.sees("other", "author")
	r.gives("author", k.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"author:DEMO-81"}, r.takers())
}

func TestHandBacks_AConflictOfABusyAuthor(t *testing.T) {
	r := newHand(t, "author", "other")
	k := r.conflict("DEMO-81", taskmodel.PriorityMedium, "author")
	r.sees("other")
	r.gives("other", k.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"other:DEMO-81"}, r.takers())
}

// Everyone busy: the back says so and is tried again, then it is given once.
func TestHandBacks_AConflictWaitsForAFreeSession(t *testing.T) {
	r := newHand(t, "author", "other")
	k := r.conflict("DEMO-81", taskmodel.PriorityMedium, "author")
	r.sees()
	r.sees()
	r.soon(r.look(), time.Minute)
	assert.Empty(t, r.given)
	r.reason(k.Task, "No session for tasks is free")

	r.sees("author")
	r.gives("author", k.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"author:DEMO-81"}, r.takers())
}

// One free session and two backs: the one with the open pull request comes first.
func TestHandBacks_AConflictRanksAsAnOpenPullRequest(t *testing.T) {
	r := newHand(t, "one")
	plain := r.back("DEMO-81", taskmodel.PriorityHigh, "")
	k := r.conflict("DEMO-82", taskmodel.PriorityMedium, "")
	r.sees("one")
	r.gives("one", k.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-82"}, r.takers())
	r.reason(plain.Task, "No session for tasks is free")
}
