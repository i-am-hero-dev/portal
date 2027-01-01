package reaction

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// An attempt that decides its verdict and then loses the record files nothing: deciding
// has no side effect, and filing waits for the post of the verdict that was stored.
func TestSettle_ALostSettleFilesNothing(t *testing.T) {
	d, run := newDesk(tasktier.HoldsBoth), bson.NewObjectID()
	d.r.Attempts = []Attempt{{RunID: run, Model: "claude-sonnet-5-6"}}
	// The conditional write finds the record taken by another attempt.
	lost := NewMockSettler(t)
	lost.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(d.Get)
	lost.EXPECT().Settle(mock.Anything, mock.Anything, run, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(false, nil).Once()
	decided := 0
	v := &Verdicts{Store: lost, Wake: func(context.Context, bson.ObjectID) error { return nil }, Log: zap.NewNop(),
		Decides: func(context.Context, *Record, *taskmodel.Review) (bool, error) { decided++; return true, nil }}
	rv := aBack(taskmodel.SeverityShould)
	rv.FollowUps = []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityNit, What: "a typo"}}
	require.ErrorIs(t, v.Settle(t.Context(), d.r.ID, run, rv, 0), ErrNotWaiting)
	assert.Equal(t, 1, decided)
}

// A set-aside verdict whose record says to file: the post files it before the comment, a
// post that failed after filing files again (the follow-up task adds nothing twice), and a
// verdict that is not to be filed is posted without.
func TestPost_ASetAsideVerdictIsFiled(t *testing.T) {
	for _, want := range []bool{true, false} {
		d := newDesk(tasktier.HoldsBoth)
		d.settle(taskmodel.ReviewOK)
		d.r.ForRelease, d.r.FileFollowUps = true, want
		d.r.Verdict.Foreign = true
		d.r.Verdict.FollowUps = []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityNit, What: "a typo"}, {Severity: taskmodel.SeverityShould, What: "remaining"}}
		filed, fail := 0, true
		e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d,
			File: func(_ context.Context, _ *Record, rv *taskmodel.Review) error {
				filed++
				if fail {
					fail = false
					return errors.New("the follow-up task could not be read")
				}
				rv.FollowUpTask = "DEMO-2"
				return nil
			}}
		err := e.post(t.Context(), d.recordCopy())
		if !want {
			require.NoError(t, err)
			assert.Zero(t, filed)
			continue
		}
		require.Error(t, err, "nothing is posted before it is filed")
		assert.Empty(t, d.reviews)
		require.NoError(t, e.post(t.Context(), d.recordCopy()))
		assert.Equal(t, 2, filed)
		require.Len(t, d.reviews, 1)
		assert.Equal(t, "DEMO-2", d.reviews[0].FollowUpTask)
	}
}

func (d *desk) recordCopy() *Record { r := d.r; return &r }

// An own verdict is filed when it is posted, and the comment names the task with the list
// that OKStands left in it.
func TestPost_AnOwnVerdictNamesItsFollowUpTask(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.settle(taskmodel.ReviewOK)
	d.r.Verdict.FollowUps = []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityNit, What: "a"}, {Severity: taskmodel.SeverityNit, What: "b"}}
	files := func(_ context.Context, _ *Record, rv *taskmodel.Review) error {
		rv.FollowUpTask, rv.FollowUps = "DEMO-2", rv.FollowUps[:1] // filed, and shortened to fit
		return nil
	}
	e := &Effects{Records: d, Tasks: deskTasks{d}, Said: d, Deliveries: d, Merge: d, Owner: d, OKStands: files}
	require.NoError(t, e.post(t.Context(), d.recordCopy()))
	require.Len(t, d.reviews, 1)
	assert.Equal(t, "DEMO-2", d.reviews[0].FollowUpTask)
	assert.Len(t, d.reviews[0].FollowUps, 1)
}
