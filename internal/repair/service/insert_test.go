package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/repair/service"
	runmodel "iamhero.dev/internal/runner/model"
)

var (
	errLost = errors.New("the answer of the insert was lost")
	errAway = errors.New("mongo is away")
)

// losesTheInsert is a look whose run is inserted but whose answer is lost; readable says
// whether the run can be read right after.
func (r *rig) losesTheInsert(readable bool) (*model.Lane, *runmodel.Run) {
	l, run := &model.Lane{}, &runmodel.Run{}
	r.free(nil, "h1")
	r.mayRun(nil)
	r.reserve(l, true)
	made := r.makes(l, "h1")
	lost := r.create(run, errLost).NotBefore(made)
	mock.InOrder(r.missing(l), r.current(at("h1")), lost)
	if readable {
		r.runRead(run).NotBefore(lost) // found by its id
		r.again(l, run)
	} else {
		r.runs.EXPECT().Get(anyCtx, alice, idOf(l)).Return(nil, errAway).Once().NotBefore(lost)
	}
	return l, run
}

// The insert's answer was lost and the run cannot be read: unsure, nothing ends; the
// next sweep finds or makes the run of the reserved id.
func TestInsert_UncertainNeverEnds(t *testing.T) {
	r := newRig(t)
	l, run := r.losesTheInsert(false)
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, errLost)
	assert.Zero(t, r.watched)
	l.Phase = model.Made
	r.read(r.review())
	r.runRead(run)
	r.sweep(l)
	assert.Equal(t, l.RunID, run.ID)
	assert.True(t, run.Live)
	assert.Equal(t, 1, r.watched)
}

// A lost answer of the insert is carried through admit, lease and start on the reserved
// id: the run is inserted once, whether it can be read at once or only at the next look.
func TestInsert_ALostAnswerStartsOnTheReservedID(t *testing.T) {
	for name, readable := range map[string]bool{"readable": true, "unreadable": false} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			l, run := r.losesTheInsert(readable)
			id, err := r.svc.Admit(r.ctx, r.ask("h1"))
			if !readable {
				require.ErrorIs(t, err, errLost)
				l.Phase = model.Made
				r.get(l)
				r.read(r.review())
				r.runRead(run)
				id, err = r.svc.Admit(r.ctx, r.ask("h1"))
			}
			require.NoError(t, err)
			require.Equal(t, l.RunID, id)
			assert.Equal(t, id, run.ID)
			r.runRead(leased(run, machine, 1)) // a runner took the reserved id
			r.atHead(l)
			r.authorizes(l, 1, true)
			answer, err := r.svc.Start(r.ctx, alice, id, machine, 1)
			require.NoError(t, err)
			assert.Equal(t, service.AnswerOK, answer)
		})
	}
}
