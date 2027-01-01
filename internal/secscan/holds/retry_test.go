package holds_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan/holds"
	"iamhero.dev/internal/secscan/model"
)

// A finding that is holding is not judged again, and its pages are told again.
func TestSweep_AHoldingFindingGoesOn(t *testing.T) {
	r, f := newRig(t), finding()
	r.queued([]model.Finding{f}, nil)
	r.holdsOnce(f, nil)
	r.release.EXPECT().Announce(mock.Anything, f.ProjectID).Once()
	r.decides(f, model.HoldHolding, model.Held, true)
	failed, err := r.Sweep(context.Background())
	require.NoError(t, err)
	assert.Zero(t, failed)
}

// A hold that fails stays in its queue, at the back.
func TestSweep_AHoldThatFailsIsTriedLater(t *testing.T) {
	r, f := newRig(t), finding()
	r.queued([]model.Finding{f}, nil)
	r.holdsOnce(f, errors.New("away"))
	r.looked(f, model.HoldHolding)
	failed, err := r.Sweep(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, failed)
}

// Each queue has half of the pass, and takes what the other one does not need.
func TestSweep_TheQueuesShareThePass(t *testing.T) {
	for name, c := range map[string]struct{ holding, pending, held, judged int }{
		"both full":     {holding: 20, pending: 20, held: 10, judged: 10},
		"few pending":   {holding: 20, pending: 3, held: 17, judged: 3},
		"few holding":   {holding: 2, pending: 20, held: 2, judged: 18},
		"only holding":  {holding: 20, held: 20},
		"only pending":  {pending: 20, judged: 20},
		"nothing to do": {},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			many := func(n int) (out []model.Finding) {
				for range n {
					f := finding()
					f.TaskKey = "" // judged without the line: its project is gone
					out = append(out, f)
				}
				return out
			}
			r.queued(many(c.holding), many(c.pending))
			r.release.EXPECT().HoldOnce(mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("away")).Maybe()
			r.store.EXPECT().LookedAtHold(mock.Anything, mock.Anything, model.HoldHolding, now).Return(nil).Maybe()
			r.store.EXPECT().DecideHold(mock.Anything, mock.Anything, model.HoldPending, model.HoldUnknown, mock.Anything).Return(true, nil).Maybe()
			failed, err := r.Sweep(context.Background())
			require.NoError(t, err)
			assert.Equal(t, c.held, failed)
			assert.Len(t, calls(r, "DecideHold"), c.judged)
			assert.LessOrEqual(t, c.held+c.judged, holds.Batch)
		})
	}
}

func calls(r *rig, method string) (out []mock.Call) {
	for _, c := range r.store.Calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}
