package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// The author works on something else: another free session gets the back at the first look,
// and a back never waits behind other work.
func TestHandBacks_ABusyAuthor(t *testing.T) {
	r := newHand(t, "author", "other")
	first := r.back("DEMO-81", taskmodel.PriorityHigh, "author")
	more := r.back("DEMO-82", taskmodel.PriorityMedium, "author")
	r.sees("other")
	r.gives("other", first.Task)
	r.sees()
	next := r.look()
	assert.Equal(t, []string{"other:DEMO-81"}, r.takers())
	r.reason(more.Task, "No session for tasks is free")
	r.soon(next, time.Minute)

	r.backs = r.backs[1:]
	r.sees("author")
	r.gives("author", more.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"other:DEMO-81", "author:DEMO-82"}, r.takers(), "the first one that is free")
	assert.Len(t, r.reasons(more.Task), 1)
}

// The session that looked free takes other work before the assignment is written, or before
// its message is.
func TestHandBacks_TheSessionGotWorkMeanwhile(t *testing.T) {
	for name, before := range map[string]bool{"before the write": true, "before the message": false} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "author", "two")
			k := r.back("DEMO-81", taskmodel.PriorityMedium, "author")
			r.sees("author", "two")
			if before {
				r.able("author", "author")
				r.freeBut("author", bson.ObjectID{})
			} else {
				r.fits("author", bson.ObjectID{})
				r.able("author", "author")
				r.freeBut("author", k.Task.ID)
			}
			r.gives("two", k.Task)
			r.sees()
			r.look()
			assert.Equal(t, []string{"two:DEMO-81"}, r.takers())
			assert.Empty(t, r.reasons(k.Task))
		})
	}
}

// Another look, also one of another project, keeps the session for a moment: that is no
// reason to write on the task, and no run starts before the back has one or a session.
func TestHandBacks_ReservedByAnotherLook(t *testing.T) {
	r := newHand(t, "one")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.elsewhere["one"] = true
	r.sees("one")
	next := r.look()
	assert.Empty(t, r.given)
	assert.Empty(t, r.reasons(k.Task))
	assert.Zero(t, r.went, "no run")
	require.Len(t, r.kept, 1)
	assert.Contains(t, r.kept[0], "being given a task right now")
	r.set.NotStarted = r.kept[0] // as the next look reads it
	r.soon(next, time.Minute)

	r.elsewhere["one"] = false
	r.sees("one")
	r.gives("one", k.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-81"}, r.takers())
	assert.Equal(t, 1, r.went)
	require.Len(t, r.kept, 2)
	assert.Empty(t, r.kept[1])
}

// A look gives back what it kept, also when nothing was given, under the id it kept it with.
func TestHandBacks_ALookGivesItsSessionsBack(t *testing.T) {
	r := newHand(t, "one", "two")
	r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.give = func(context.Context, *orchestrator.HandOut) error { return errStore }
	r.sees("one", "two")
	r.sees("two")
	r.look()
	require.NotEmpty(t, r.looks)
	assert.NotEqual(t, bson.ObjectID{}, r.looks[0])
	assert.Equal(t, r.looks[:1], r.ended)
}

// A session whose computer is away is not free: the back says so and is tried every minute.
func TestHandBacks_TheComputerIsAway(t *testing.T) {
	r := newHand(t, "one")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.sees()
	r.sees()
	next := r.look()
	assert.Empty(t, r.given)
	r.reason(k.Task, "or its computer cannot be reached")
	assert.Equal(t, time.Minute, next.At.Sub(r.now))
}
