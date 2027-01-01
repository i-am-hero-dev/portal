package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestStart_ALostRunIsNotStartedAgain(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	d.holds(r, nil)
	d.loses(r)
	d.merge(second)
	got := d.start()
	assert.Equal(t, r.ID, got.ID)
	assert.Equal(t, model.StateNotRun, got.State)
	assert.Len(t, d.runs, 1)
	d.adds()
	d.queues("", nil)
	assert.Equal(t, 2, d.start().Number)
}

// The result comes while the look finds the run over: the commit that landed right
// after it is not forgotten.
func TestLook_TheResultComesAtThatMoment(t *testing.T) {
	d := newDesk(t)
	r := d.walking()
	d.holds(r, nil)
	d.hasRun(r, true)
	passed := checked(r, model.StatePassed)
	var posted, late *model.End
	d.walks.EXPECT().Walk(ofAlice, r).Run(func(context.Context, *model.Round) {
		d.reads(r)
		posted = d.ends(r, func() { d.holds(passed, passed) })
		assert.NoError(t, d.results.Finish(d.ctx, r.RunID, walk(first)))
		d.merge(second)
		late = d.endsTooLate(r)
	}).Return(gone, nil).Once()
	next := d.adds()
	d.walks.EXPECT().Walk(ofAlice, mock.Anything).Return("", nil).Once()
	assert.Equal(t, service.LookWalking, d.look())
	assert.Equal(t, model.StatePassed, posted.State)
	assert.Equal(t, model.StateNotRun, late.State, "the look's own end comes too late")
	assert.Equal(t, 2, next.Number)
	assert.Equal(t, second, next.SHA)
}

func TestLook_CancelledBeforeTheRunWasQueued(t *testing.T) {
	d := newDesk(t)
	r := d.adds()
	d.queues("", &reaction.NotNow{Why: "no reviews left today"})
	require.Equal(t, service.LookLater, d.look())
	d.epic.Status = taskmodel.StatusCancelled
	d.holds(r, nil)
	d.hasRun(r, false)
	wrote := d.ends(r, func() { d.holds(notRun(r, "the epic was cancelled before the walk could start"), nil) })
	assert.Equal(t, service.LookOver, d.look())
	assert.Len(t, d.runs, 1, "only the call that was refused")
	assert.Equal(t, model.StateNotRun, wrote.State)
}

func TestLook_NobodyIsKnownToHaveAsked(t *testing.T) {
	d := newDesk(t)
	d.runner = map[bson.ObjectID]string{d.subs[1].ID: "bob"}
	r := d.adds()
	d.queues("", nil)
	_, err := d.rounds.Look(d.ctx, d.epic.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "bob", r.OwnerID)

	d = newDesk(t)
	r = d.adds()
	d.queues("", nil)
	_, err = d.rounds.Look(d.ctx, d.epic.ID, "")
	require.NoError(t, err)
	assert.Equal(t, "alice", r.OwnerID, "the tenant")
}
