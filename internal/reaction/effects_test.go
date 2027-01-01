package reaction

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func TestFinishTwiceSaysItOnce(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.settle(taskmodel.ReviewBack)
	e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}
	require.NoError(t, e.Finish(t.Context(), d.r.ID))
	d.status = taskmodel.StatusReview // handed over again
	require.NoError(t, e.Finish(t.Context(), d.r.ID))
	assert.Len(t, d.reviews, 1)
	assert.Len(t, d.moves, 1)
}

// Only an ok that is about the newest commit may undo the move of a back.
func TestFinish_AnOkMayUndoTheMoveOfABack(t *testing.T) {
	for name, tc := range map[string]struct {
		verdict string
		stale   bool
		want    int
	}{"an ok": {taskmodel.ReviewOK, false, 1}, "a back": {taskmodel.ReviewBack, false, 0}, "an ok of an older commit": {taskmodel.ReviewOK, true, 0}} {
		d := newDesk(tasktier.HoldsBoth)
		d.settle(tc.verdict)
		d.r.Stale = tc.stale
		e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}
		require.NoError(t, e.Finish(t.Context(), d.r.ID))
		assert.Equal(t, tc.want, d.restored, name)
	}
}

// The author takes the task back and hands it over again while the back of the
// round before is worked on. The new round stays in review.
func TestEffects_ABackOfAnEarlierRoundMovesNothing(t *testing.T) {
	for name, set := range map[string]func(d *desk){
		"after the task was read":        func(d *desk) { d.afterRead = d.handOverAgain },
		"while the verdict is published": func(d *desk) { d.afterReview = d.handOverAgain },
		"before the step runs a second time": func(d *desk) {
			d.said["reaction-"+d.r.ID.Hex()+"-verdict"] = true
			d.reviews = append(d.reviews, d.r.Verdict)
			d.handOverAgain()
		},
		"settled before the round was kept":    func(d *desk) { d.r.Round = nil },
		"with a newer commit, before the read": func(d *desk) { d.afterRead = func() { d.r.Stale = true } },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesk(tasktier.HoldsBoth)
			d.settle(taskmodel.ReviewBack)
			set(d)
			e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}
			require.NoError(t, e.Finish(t.Context(), d.r.ID))
			assert.Len(t, d.reviews, 1, "the verdict is kept")
			assert.Empty(t, d.moves)
			assert.Equal(t, taskmodel.StatusReview, d.status)
		})
	}
}

// A back that was advice comes to count with a later hand-over of the same commit:
// it is about that round then.
func TestEffects_ABackAskedForAgainMovesTheTask(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.settle(taskmodel.ReviewBack)
	d.handOverAgain()
	d.r.Round = &d.steps
	e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}
	require.NoError(t, e.Finish(t.Context(), d.r.ID))
	assert.Equal(t, []string{taskmodel.StatusInProgress}, d.moves)
}

// All moves and the verdict are in one millisecond, so as MongoDB keeps them they
// have the same time.
func TestEffects_ABackAndAHandOverInTheSameMillisecond(t *testing.T) {
	stored := func(at time.Time) time.Time {
		raw, err := bson.Marshal(taskmodel.StatusChange{ChangedAt: at})
		require.NoError(t, err)
		var c taskmodel.StatusChange
		require.NoError(t, bson.Unmarshal(raw, &c))
		return c.ChangedAt
	}
	d := newDesk(tasktier.HoldsBoth)
	d.settle(taskmodel.ReviewBack)
	given := time.Date(2026, 12, 27, 19, 0, 0, 0, time.UTC)
	d.r.EndedAt = &given
	d.at = stored(given.Add(900 * time.Microsecond))
	require.True(t, d.at.Equal(given))
	d.afterReview = d.handOverAgain
	e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}
	require.NoError(t, e.Finish(t.Context(), d.r.ID))
	assert.Empty(t, d.moves)
	assert.Equal(t, taskmodel.StatusReview, d.status)
}

// The owner hears once that nobody reviewed a change that waits for a review;
// an advisory review that did not happen is only a comment.
func TestFinish_TellsTheOwnerOnceThatNobodyReviewed(t *testing.T) {
	for holds, want := range map[string]int{tasktier.HoldsClose: 1, tasktier.HoldsNone: 0} {
		d := newDesk(holds)
		d.r.State, d.r.Reason = StateExpired, "no verdict within 30 minutes"
		e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d}
		for range 2 {
			require.NoError(t, e.Finish(t.Context(), d.r.ID))
		}
		assert.Len(t, d.comments, 1)
		assert.Len(t, d.told, want)
		assert.Empty(t, d.moves, "it keeps waiting where it is")
	}
}

// The review that gave the verdict was started by somebody else, who did the rest.
func TestFinish_ATakenVerdictDoesNothingTwice(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.settle(taskmodel.ReviewBack)
	d.r.Taken = true
	d.play(t, nil)
	assert.Empty(t, d.reviews)
	assert.Empty(t, d.moves)
	assert.Empty(t, d.comments)
	assert.Empty(t, d.started)
}
