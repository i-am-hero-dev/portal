package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// Every session gets it 3 times, the one that had it fewer times first. Then nobody does, and
// the task says so.
func TestHandBacks_ThreeTriesForEach(t *testing.T) {
	r := newHand(t, "one", "two")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	var want []string
	for i := range 6 {
		to := []string{"one", "two"}[i%2]
		want = append(want, to+":DEMO-81")
		r.sees("one", "two")
		r.gives(to, k.Task)
		r.sees()
		r.look()
		r.backs[0].Tries[to]++
	}
	assert.Equal(t, want, r.takers())
	r.sees("one", "two")
	r.sees()
	r.look()
	assert.Len(t, r.given, 6)
	r.reason(k.Task, "Every open session for tasks")
}

// A session that gave it away does not get it again.
func TestHandBacks_GivenAway(t *testing.T) {
	r := newHand(t, "one", "two")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.backs[0].Refused = []string{"one", "two"}
	r.sees("one", "two")
	r.sees()
	r.look()
	assert.Empty(t, r.given)
	r.reason(k.Task, "Every open session for tasks")
}

// An author that drops it gets it again before anybody else, but not for ever.
func TestHandBacks_AnAuthorThatDropsIt(t *testing.T) {
	r := newHand(t, "two", "author")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "author")
	for range orchestrator.MaxTries {
		r.sees("two", "author")
		r.gives("author", k.Task)
		r.sees()
		r.look()
		r.backs[0].Tries["author"]++
	}
	r.sees("two", "author")
	r.gives("two", k.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"author:DEMO-81", "author:DEMO-81", "author:DEMO-81", "two:DEMO-81"}, r.takers())
	assert.Empty(t, r.reasons(k.Task))
}

// A session that cannot be reached is passed over: another one gets the task at once. With
// nobody else a comment says so, and it gets it when it is back.
func TestHandBacks_UnreachableSession(t *testing.T) {
	for name, author := range map[string]string{"the author": "one", "any session": ""} {
		t.Run(name, func(t *testing.T) {
			away := func(_ context.Context, h *orchestrator.HandOut) error {
				if h.SessionID == "one" {
					return orchestrator.ErrNotReached
				}
				return nil
			}
			r := newHand(t, "one", "two")
			first := r.back("DEMO-81", taskmodel.PriorityMedium, author)
			r.give = away
			r.sees("one", "two")
			r.gives("two", first.Task)
			r.sees()
			r.look()
			assert.Equal(t, []string{"two:DEMO-81"}, r.takers())

			alone := newHand(t, "one")
			k := alone.back("DEMO-81", taskmodel.PriorityMedium, author)
			alone.give = away
			alone.sees("one")
			alone.sees()
			alone.look()
			assert.Empty(t, alone.given)
			alone.reason(k.Task, "cannot reach any of them")
			alone.give = nil
			alone.sees("one")
			alone.gives("one", k.Task)
			alone.sees()
			alone.look()
			assert.Equal(t, []string{"one:DEMO-81"}, alone.takers())
		})
	}
}
