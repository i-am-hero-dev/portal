package filing_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/task"
)

// runsOwed expects a run of the filing of a round that only owes.
func (r *rig) runsOwed(rd *model.Round) {
	r.linkStarts(rd)
	r.reads(rd)
}

// A failed comment or live update is tried again alone; what was done is not done again.
func TestFile_AFailedEffectIsTriedAgainAlone(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	now := r.reopenedBy(rd)
	down := errors.New("no answer")

	r.runsOwed(owed(rd, now, model.EffectParent, model.EffectAudit, model.EffectNotice))
	r.taskIs(now)
	r.noted(now, down)
	r.tasks.EXPECT().PublishQAReopen(mock.Anything, now).Return(down).Once()
	step, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
	assert.Zero(t, step.Pending)

	r.runsOwed(owed(rd, now, model.EffectParent, model.EffectAudit, model.EffectNotice))
	r.taskIs(now)
	r.noted(now, nil)
	r.acks(rd, old.Key, model.EffectComment, true)
	r.publishes(rd, old.Key, now)
	r.delivered(rd, old.Key)
	_, err = r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
}

// Another run claimed the history row and the message: neither is sent twice.
func TestFile_AnEffectClaimedByAnotherRunIsNotSent(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	now := r.reopenedBy(rd)
	r.runsOwed(owed(rd, now, model.EffectParent, model.EffectComment, model.EffectEvent))
	r.taskIs(now)
	r.acks(rd, old.Key, model.EffectAudit, false)
	r.taskIs(now)
	r.acks(rd, old.Key, model.EffectNotice, false)
	r.delivered(rd, old.Key)

	_, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
}

// The task moved on: the holder hears nothing of the old move.
func TestFile_ALaterMoveSendsNoNotice(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	now := r.reopenedBy(rd)
	now.StatusHistory = append(now.StatusHistory, now.StatusHistory...)
	r.runsOwed(owed(rd, now, model.EffectParent, model.EffectComment, model.EffectAudit, model.EffectEvent))
	r.taskIs(now)
	r.acks(rd, old.Key, model.EffectNotice, true)
	r.taskIs(now)
	r.delivered(rd, old.Key)

	_, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
}

// A record that was settled before the move reopens nothing.
func TestFile_ASettledRecordReopensNothing(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	r.reads(rd)
	r.unchanged(r.child)
	r.found(old.Key, r.child)
	r.rounds.EXPECT().Owe(mock.Anything, rd.ID, old.Key, r.child.ID).Return(false, nil).Once()
	r.reads(moved(rd, old.Key))

	_, err := r.filer.Write(t.Context(), rd.ID)
	require.NoError(t, err)
}

// A cancelled record still delivers a move that was made; without a move it owes nothing.
func TestFile_ACancelledRecordDeliversTheMoveThatWasMade(t *testing.T) {
	cancelledOwing := func(rd *model.Round, out *model.Round) *model.Round {
		out.Filings[0].State = model.FilingCancelled
		return out
	}
	t.Run("moved", func(t *testing.T) {
		r := newRig(t)
		rd, old := r.again()
		now := r.reopenedBy(rd)
		r.runsOwed(cancelledOwing(rd, owed(rd, now)))
		r.delivers(rd, old.Key, now, nil)
		_, err := r.filer.Link(t.Context(), rd.ID)
		require.NoError(t, err)
	})
	for name, age := range map[string]time.Duration{"just cancelled, the move may come": time.Minute, "cancelled long ago": 2 * time.Hour} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			rd, old := r.again()
			read := cancelledOwing(rd, owed(rd, r.child))
			at := r.now.Add(-age)
			read.Filings[0].At = &at
			r.runsOwed(read)
			r.taskIs(r.child)
			if age > time.Hour {
				r.delivered(rd, old.Key)
			}
			_, err := r.filer.Link(t.Context(), rd.ID)
			require.NoError(t, err)
		})
	}
}

// A task that is gone for good ends what its record owes.
func TestFile_AMissingTaskEndsWhatItsRecordOwes(t *testing.T) {
	r := newRig(t)
	rd, old := r.again()
	now := r.reopenedBy(rd)
	r.runsOwed(owed(rd, now))
	r.tasks.EXPECT().FindByIDWithDeleted(mock.Anything, now.ID).Return(nil, task.ErrTaskNotFound).Once()
	r.delivered(rd, old.Key)

	_, err := r.filer.Link(t.Context(), rd.ID)
	require.NoError(t, err)
}
