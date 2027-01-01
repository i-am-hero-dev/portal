package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

func (d *desk) look() string {
	d.t.Helper()
	state, err := d.rounds.Look(d.ctx, d.epic.ID, "alice")
	require.NoError(d.t, err)
	return state
}

// again reopens a subtask and closes it: its number of moves grows.
func (d *desk) again() {
	d.subs[0].StatusHistory = append(d.subs[0].StatusHistory, taskmodel.StatusChange{To: taskmodel.StatusInProgress}, taskmodel.StatusChange{To: taskmodel.StatusDone})
}

// Another look stores its round between the read and the write of this one.
func TestLook_TwoAtOnce(t *testing.T) {
	d := newDesk(t)
	other := d.walking()
	d.addLosesTo(other)
	for range 2 {
		d.hasRun(other, true)
		d.queues("", nil)
		assert.Equal(t, service.LookWalking, d.look())
	}
	assert.Equal(t, []bson.ObjectID{other.RunID, other.RunID}, d.runs, "never a run of the round that lost")
}

func TestLook_TheAnswerOfTheQueueWasLost(t *testing.T) {
	d := newDesk(t)
	r := d.adds()
	d.queues("", errDown)
	_, err := d.rounds.Look(d.ctx, d.epic.ID, "alice")
	require.ErrorIs(t, err, errDown)

	d.holds(r, nil)
	d.hasRun(r, true)
	d.queues("", nil)
	assert.Equal(t, service.LookWalking, d.look())
	assert.Equal(t, []bson.ObjectID{r.RunID, r.RunID}, d.runs, "the same run again")
	assert.Equal(t, 1, r.Number)
}

func TestLook_ALostRun(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	d.holds(r, nil)
	_, wrote := d.loses(r)
	for range 3 {
		assert.Equal(t, service.LookOver, d.look(), "no other round is stored")
	}
	assert.Equal(t, model.End{State: model.StateNotRun, Reason: gone}, *wrote)
	assert.Equal(t, []bson.ObjectID{r.RunID}, d.runs)
}

func TestLook_WhatStartsTheNext(t *testing.T) {
	for name, change := range map[string]func(*desk){
		"a subtask reopened and closed": (*desk).again,
		"an answer of the owner":        func(d *desk) { d.epic.Questions[0].Answer = "Everybody." },
		"a commit":                      func(d *desk) { d.merge(second) },
	} {
		for _, end := range []string{"lost", "checked", "not run"} {
			t.Run(name+" after "+end, func(t *testing.T) {
				d := newDesk(t)
				r := d.walking()
				switch end {
				case "lost":
					d.holds(r, nil)
					d.loses(r)
				case "checked":
					passed := checked(r, model.StatePassed)
					d.holds(passed, passed)
				default:
					d.holds(with(notRun(r, "no app"), func(c *model.Round) { c.Posted = true }), nil)
				}
				require.Equal(t, service.LookOver, d.look())
				change(d)
				next := d.adds()
				d.queues("", nil)
				assert.Equal(t, service.LookWalking, d.look())
				assert.Equal(t, 2, next.Number)
				assert.Equal(t, next.RunID, d.runs[len(d.runs)-1])
			})
		}
	}
}

func TestLook_NothingNew(t *testing.T) {
	d := newDesk(t)
	passed := checked(d.walking(), model.StatePassed)
	d.holds(passed, passed)
	d.noOne = "no computer of yours"
	assert.Equal(t, service.LookOver, d.look(), "a checked round")

	d = newDesk(t)
	d.noOne = "no computer of yours"
	r := d.adds()
	assert.Equal(t, service.LookOver, d.look())
	assert.Equal(t, model.StateNotRun, r.State)
	d.holds(r, nil)
	d.noOne = ""
	assert.Equal(t, service.LookOver, d.look(), "one that was not run")
	assert.Empty(t, d.runs)
	d.adds()
	d.queues("", nil)
	assert.Equal(t, 2, d.start().Number, "somebody asks for it by hand")
}

func TestLook_ChangedDuringTheWalk(t *testing.T) {
	for name, c := range map[string]struct {
		end   func(*desk, *model.Round) *model.End
		state string
	}{
		"then its run is lost": {func(d *desk, r *model.Round) *model.End {
			_, wrote := d.loses(r)
			return wrote
		}, model.StateNotRun},
		"it is stale": {func(d *desk, r *model.Round) *model.End {
			d.reads(r)
			wrote := d.ends(r, func() { d.holds(stale(r, contractChanged), nil) })
			require.Error(d.t, d.results.Finish(d.ctx, r.RunID, walk(first)))
			return wrote
		}, model.StateStale},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			r := d.walking()
			d.holds(r, nil)
			d.again()
			d.hasRun(r, true)
			d.queues("", nil)
			require.Equal(t, service.LookWalking, d.look(), "one walks at a time")
			require.Equal(t, []bson.ObjectID{r.RunID}, d.runs)

			wrote := c.end(d, r)
			next := d.adds()
			d.queues("", nil)
			assert.Equal(t, service.LookWalking, d.look())
			assert.Equal(t, c.state, wrote.State)
			assert.Equal(t, 2, next.Number)
		})
	}
}

func TestLook_AnUnfinishedEpic(t *testing.T) {
	for name, change := range map[string]func(*desk){
		"a subtask is open":     func(d *desk) { d.subs[1].Status = taskmodel.StatusInProgress },
		"no subtasks":           func(d *desk) { d.subs = nil },
		"the epic is cancelled": func(d *desk) { d.epic.Status = taskmodel.StatusCancelled },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(t)
			change(d)
			assert.Equal(t, service.LookOver, d.look())
			d.store.AssertNumberOfCalls(t, "Add", 0) // not even a round that was not run

			d = newDesk(t)
			r := d.walking()
			d.holds(r, nil)
			change(d)
			_, wrote := d.loses(r)
			assert.Equal(t, service.LookOver, d.look())
			assert.Equal(t, model.StateNotRun, wrote.State)
			d.store.AssertNumberOfCalls(t, "Add", 0)
		})
	}
}

func TestLook_BackToTheSameContract(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	was := d.epic.Description
	d.epic.Description = "Another one."
	d.reads(r)
	d.ends(r, nil)
	require.Error(t, d.results.Finish(d.ctx, r.RunID, walk(first)))
	d.epic.Description = was
	d.holds(stale(r, contractChanged), nil)
	next := d.adds()
	d.queues("", nil)
	assert.Equal(t, service.LookWalking, d.look())
	assert.Equal(t, 2, next.Number)
}

func TestLook_TheBudgetIsUsedUp(t *testing.T) {
	d := newDesk(t)
	r := d.adds()
	d.queues("", &reaction.NotNow{Why: "no reviews left today"})
	assert.Equal(t, service.LookLater, d.look())
	d.holds(r, nil)
	d.hasRun(r, false)
	d.queues("", nil)
	assert.Equal(t, service.LookWalking, d.look())
	assert.Equal(t, 1, r.Number)
	assert.Equal(t, []bson.ObjectID{r.RunID, r.RunID}, d.runs)
}
